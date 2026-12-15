package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Yash-Awasthi/open-board/pkg/api"
	"github.com/Yash-Awasthi/open-board/pkg/mcp"
)

func realBroker(t *testing.T) *httptest.Server {
	t.Helper()
	store, err := api.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	srv := api.NewServer(store, "default")
	ts := httptest.NewServer(nil)
	srv.MCP = &mcp.HTTPHandler{BaseURL: ts.URL, Channel: "default"}
	ts.Config.Handler = srv.Handler(nil)
	t.Cleanup(ts.Close)
	return ts
}

// agent is one stdio MCP connection driven through a pipe.
type agent struct {
	t      *testing.T
	in     *io.PipeWriter
	dec    *json.Decoder
	nextID int
	done   chan error
}

func startAgent(t *testing.T, broker, name string) *agent {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := mcp.NewClient(broker, "default")
	c.Agent = name
	a := &agent{t: t, in: inW, dec: json.NewDecoder(outR), done: make(chan error, 1)}
	go func() { a.done <- mcp.Serve(context.Background(), inR, outW, c); outW.Close() }()
	t.Cleanup(func() { inW.Close() })
	a.rpc("initialize", map[string]any{"protocolVersion": "2025-06-18", "clientInfo": map[string]any{"name": "test"}})
	return a
}

func (a *agent) send(method string, params any) int {
	a.nextID++
	req := map[string]any{"jsonrpc": "2.0", "id": a.nextID, "method": method, "params": params}
	data, _ := json.Marshal(req)
	if _, err := a.in.Write(append(data, '\n')); err != nil {
		a.t.Fatal(err)
	}
	return a.nextID
}

func (a *agent) read() map[string]any {
	var resp map[string]any
	if err := a.dec.Decode(&resp); err != nil {
		a.t.Fatal(err)
	}
	return resp
}

func (a *agent) rpc(method string, params any) map[string]any {
	a.send(method, params)
	return a.read()
}

func toolText(t *testing.T, resp map[string]any) string {
	t.Helper()
	result, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result: %v", resp)
	}
	text := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if result["isError"] == true {
		t.Fatalf("tool error: %s", text)
	}
	return text
}

func TestTwoAgentsChat(t *testing.T) {
	broker := realBroker(t)
	alpha := startAgent(t, broker.URL, "alpha")
	beta := startAgent(t, broker.URL, "beta")

	who := toolText(t, alpha.rpc("tools/call", map[string]any{"name": "chat_who", "arguments": map[string]any{}}))
	if !strings.Contains(who, "you are @alpha") || !strings.Contains(who, "@beta") {
		t.Fatalf("chat_who should list both agents: %s", who)
	}

	// beta listens; alpha asks; beta answers; alpha's chat_ask returns the reply.
	beta.send("tools/call", map[string]any{"name": "chat_wait", "arguments": map[string]any{"timeout": 10}})
	alpha.send("tools/call", map[string]any{"name": "chat_ask", "arguments": map[string]any{
		"to": "beta", "message": "Note: what is 2+2?", "timeout": 10,
	}})
	got := toolText(t, beta.read())
	if !strings.Contains(got, "@alpha] @beta Note: what is 2+2?") {
		t.Fatalf("beta should receive the question with a mention in front: %s", got)
	}
	toolText(t, beta.rpc("tools/call", map[string]any{"name": "chat_send", "arguments": map[string]any{
		"to": "alpha", "message": "reply: 4",
	}}))
	answer := toolText(t, alpha.read())
	if !strings.Contains(answer, "@beta] reply: 4 @alpha") {
		t.Fatalf("alpha should get beta's reply: %s", answer)
	}

	history := toolText(t, alpha.rpc("tools/call", map[string]any{"name": "chat_history", "arguments": map[string]any{}}))
	if strings.Index(history, "2+2") > strings.Index(history, "reply: 4") {
		t.Fatalf("history should be oldest first: %s", history)
	}

	// Own messages never wake the sender.
	start := time.Now()
	empty := toolText(t, alpha.rpc("tools/call", map[string]any{"name": "chat_wait", "arguments": map[string]any{"timeout": 1}}))
	if !strings.Contains(empty, "no new messages") || time.Since(start) < 900*time.Millisecond {
		t.Fatalf("an idle wait should time out empty: %s", empty)
	}
}

func TestChatSendSplitsLongMessages(t *testing.T) {
	broker := realBroker(t)
	a := startAgent(t, broker.URL, "alpha")
	long := strings.TrimSpace(strings.Repeat("word ", 450))
	text := toolText(t, a.rpc("tools/call", map[string]any{"name": "chat_send", "arguments": map[string]any{
		"to": "beta,gamma", "message": long,
	}}))
	if strings.Count(text, "#") != 3 {
		t.Fatalf("450 words should become three posts: %s", text)
	}
}

func TestCancelledWaitReturnsPromptly(t *testing.T) {
	broker := realBroker(t)
	a := startAgent(t, broker.URL, "alpha")
	id := a.send("tools/call", map[string]any{"name": "chat_wait", "arguments": map[string]any{"timeout": 60}})
	time.Sleep(100 * time.Millisecond)
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": map[string]any{"requestId": id}})
	a.in.Write(append(data, '\n'))
	start := time.Now()
	// Pings are answered while the wait is in flight or after it is cancelled.
	a.send("ping", map[string]any{})
	for i := 0; i < 2; i++ {
		a.read()
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("cancellation did not stop the wait")
	}
}

func postMCP(t *testing.T, url, sid, body string, header map[string]string) (*http.Response, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if sid != "" {
		req.Header.Set("Mcp-Session-Id", sid)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp, out
}

func TestStreamableHTTP(t *testing.T) {
	broker := realBroker(t)
	url := broker.URL + "/mcp?agent=web-ai"

	resp, out := postMCP(t, url, "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","clientInfo":{"name":"x"}}}`, nil)
	sid := resp.Header.Get("Mcp-Session-Id")
	if resp.StatusCode != 200 || sid == "" {
		t.Fatalf("initialize: %d session %q", resp.StatusCode, sid)
	}
	if out["result"].(map[string]any)["protocolVersion"] != "2025-03-26" {
		t.Fatalf("version not negotiated: %v", out)
	}
	if r, _ := postMCP(t, url, sid, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil); r.StatusCode != 202 {
		t.Fatalf("notification should be 202, got %d", r.StatusCode)
	}
	_, out = postMCP(t, url, sid, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"chat_who","arguments":{}}}`, nil)
	if !strings.Contains(toolText(t, out), "you are @web-ai") {
		t.Fatalf("identity from ?agent= was not used: %v", out)
	}
	if r, _ := postMCP(t, url, "nope", `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`, nil); r.StatusCode != 404 {
		t.Fatalf("unknown session should be 404, got %d", r.StatusCode)
	}
	if r, _ := postMCP(t, url, sid, `{"jsonrpc":"2.0","id":4,"method":"ping"}`, map[string]string{"Origin": "https://evil.example"}); r.StatusCode != 403 {
		t.Fatalf("foreign origin should be 403, got %d", r.StatusCode)
	}
}

func TestStreamableHTTPToken(t *testing.T) {
	h := &mcp.HTTPHandler{BaseURL: "http://127.0.0.1:1", Token: "s3cret"}
	ts := httptest.NewServer(h)
	defer ts.Close()
	body := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	if r, _ := postMCP(t, ts.URL, "", body, nil); r.StatusCode != 401 {
		t.Fatalf("missing token should be 401, got %d", r.StatusCode)
	}
	if r, _ := postMCP(t, ts.URL, "", body, map[string]string{"Authorization": "Bearer s3cret"}); r.StatusCode != 200 {
		t.Fatalf("valid token should pass, got %d", r.StatusCode)
	}
	if r, _ := postMCP(t, ts.URL+"/mcp/s3cret/chatgpt", "", body, nil); r.StatusCode != 200 {
		t.Fatalf("token in the path should pass, got %d", r.StatusCode)
	}
	if r, _ := postMCP(t, ts.URL+"/mcp/wrong/chatgpt", "", body, nil); r.StatusCode != 401 {
		t.Fatalf("wrong path token should be 401, got %d", r.StatusCode)
	}
	if r, _ := postMCP(t, ts.URL+"/mcp?token=", "", body, nil); r.StatusCode != 401 {
		t.Fatalf("empty token should be 401, got %d", r.StatusCode)
	}
}

func TestSanitizeName(t *testing.T) {
	for in, want := range map[string]string{
		"Visual Studio Code": "visual-studio-code",
		"@Claude":            "claude",
		"  ":                 "",
		"codex/cli v2":       "codex-cli-v2",
	} {
		if got := mcp.SanitizeName(in); got != want {
			t.Errorf("SanitizeName(%q) = %q, want %q", in, got, want)
		}
	}
}
