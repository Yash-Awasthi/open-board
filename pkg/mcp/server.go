// Package mcp is a scratch-built Model Context Protocol server: newline-delimited
// JSON-RPC 2.0 over stdio, or Streamable HTTP on the broker. No SDK, no Node runtime.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// ServerVersion is reported in serverInfo.
const ServerVersion = "1.1.0"

// supportedVersions lists protocol revisions this server speaks, newest first.
var supportedVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

// Client talks to a running broker.
type Client struct {
	BaseURL string
	Channel string
	// Agent is the board identity this connection acts as. Empty means: take it
	// from the MCP client's name at initialize.
	Agent string
	// PID is registered with the agent so the board can show it alive; 0 skips.
	PID  int
	HTTP *http.Client
}

// NewClient returns a client for the broker at base. The identity comes from
// OB_AGENT when set.
func NewClient(base, channel string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(base, "/"),
		Channel: channel,
		Agent:   SanitizeName(os.Getenv("OB_AGENT")),
		// No client timeout: chat waits long-poll; each call sets its own deadline.
		HTTP: &http.Client{},
	}
}

// callTimeout bounds an ordinary broker call.
const callTimeout = 20 * time.Second

func (c *Client) call(ctx context.Context, method, path string, body any, out any) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, callTimeout)
		defer cancel()
	}
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	u := c.BaseURL + path
	if c.Channel != "" && !strings.Contains(path, "channel=") {
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		u += sep + "channel=" + c.Channel
	}
	req, err := http.NewRequestWithContext(ctx, method, u, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("broker is not reachable at %s (start it with: ob serve): %w", c.BaseURL, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			return fmt.Errorf("%s", e.Error)
		}
		return fmt.Errorf("%s answered %s", path, resp.Status)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func (r rpcRequest) isNotification() bool {
	return len(r.ID) == 0 || string(r.ID) == "null"
}

// Options tightens what a connection may do. The zero value allows every write.
type Options struct {
	// Approval, when set, turns every write into a two-step exchange: the first call returns a
	// token and the action it would take, and only the repeat with "confirm" performs it.
	Approval *Approval
	// ReadOnly refuses every write outright, before the approval step.
	ReadOnly bool
}

// session is one MCP connection: its identity and in-flight calls.
type session struct {
	c    *Client
	opts Options

	mu       sync.Mutex
	agent    string
	inflight map[string]context.CancelFunc
}

func newSession(c *Client, opts Options) *session {
	s := &session{c: c, opts: opts, inflight: map[string]context.CancelFunc{}}
	if c != nil {
		s.agent = c.Agent
	}
	return s
}

func (s *session) me() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.agent == "" {
		return "agent"
	}
	return s.agent
}

// Serve reads JSON-RPC messages from in and writes responses to out until in
// is exhausted or ctx is cancelled. Tool calls run concurrently so a long
// chat_wait never blocks pings or other calls.
func Serve(ctx context.Context, in io.Reader, out io.Writer, c *Client) error {
	return ServeWith(ctx, in, out, c, Options{})
}

// ServeWith is Serve with write restrictions applied to the connection.
func ServeWith(ctx context.Context, in io.Reader, out io.Writer, c *Client, opts Options) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), 4<<20)
	enc := json.NewEncoder(out)
	var writeMu sync.Mutex
	var wg sync.WaitGroup
	var writeErr error
	write := func(resp rpcResponse) {
		writeMu.Lock()
		defer writeMu.Unlock()
		if err := enc.Encode(resp); err != nil && writeErr == nil {
			writeErr = err
			cancel()
		}
	}
	sess := newSession(c, opts)

	for scanner.Scan() {
		// Windows shells may prefix piped input with a UTF-8 BOM.
		line := bytes.TrimSpace(bytes.TrimPrefix(scanner.Bytes(), []byte("\xef\xbb\xbf")))
		if len(line) == 0 {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal(line, &req); err != nil {
			write(rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"),
				Error: &rpcError{Code: -32700, Message: "parse error: " + err.Error()}})
			continue
		}
		if ctx.Err() != nil {
			break
		}
		if req.isNotification() {
			sess.notify(req)
			continue
		}
		if req.Method == "tools/call" {
			wg.Add(1)
			go func(req rpcRequest) {
				defer wg.Done()
				write(sess.handle(ctx, req))
			}(req)
			continue
		}
		write(sess.handle(ctx, req))
	}
	// Input closed: let quick calls finish, then abandon long waits.
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(callTimeout + 5*time.Second):
		cancel()
		<-done
	}
	if writeErr != nil {
		return writeErr
	}
	if err := ctx.Err(); err != nil && err != context.Canceled {
		return err
	}
	return scanner.Err()
}

// notify handles a notification; only cancellation has an effect.
func (s *session) notify(req rpcRequest) {
	if req.Method != "notifications/cancelled" {
		return
	}
	var p struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	if json.Unmarshal(req.Params, &p) != nil {
		return
	}
	s.mu.Lock()
	cancel := s.inflight[string(p.RequestID)]
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *session) handle(ctx context.Context, req rpcRequest) rpcResponse {
	var result any
	var rerr *rpcError

	switch req.Method {
	case "initialize":
		result = s.initialize(ctx, req.Params)
	case "ping":
		result = map[string]any{}
	case "tools/list":
		result = map[string]any{"tools": toolDefinitions(s.opts)}
	case "resources/list":
		result = map[string]any{"resources": []any{}}
	case "prompts/list":
		result = map[string]any{"prompts": []any{}}
	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			rerr = &rpcError{Code: -32602, Message: "invalid params: " + err.Error()}
			break
		}
		callCtx, cancel := context.WithCancel(ctx)
		key := string(req.ID)
		s.mu.Lock()
		s.inflight[key] = cancel
		s.mu.Unlock()
		text, err := s.callTool(callCtx, params.Name, params.Arguments)
		s.mu.Lock()
		delete(s.inflight, key)
		s.mu.Unlock()
		cancel()
		if err != nil {
			result = map[string]any{
				"content": []map[string]string{{"type": "text", "text": "error: " + err.Error()}},
				"isError": true,
			}
			break
		}
		result = map[string]any{"content": []map[string]string{{"type": "text", "text": text}}}
	default:
		rerr = &rpcError{Code: -32601, Message: "method not found: " + req.Method}
	}

	if rerr != nil {
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: rerr}
	}
	return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: result}
}

func (s *session) initialize(ctx context.Context, raw json.RawMessage) map[string]any {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
		ClientInfo      struct {
			Name string `json:"name"`
		} `json:"clientInfo"`
	}
	_ = json.Unmarshal(raw, &p)
	version := supportedVersions[len(supportedVersions)-1]
	for _, v := range supportedVersions {
		if v == p.ProtocolVersion {
			version = v
			break
		}
	}

	s.mu.Lock()
	if s.agent == "" {
		s.agent = SanitizeName(p.ClientInfo.Name)
	}
	agent := s.agent
	s.mu.Unlock()
	if agent != "" && s.c != nil {
		// Best effort: the board may not be running yet; tools report that clearly.
		regCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_ = s.c.call(regCtx, http.MethodPost, "/api/agents", map[string]any{
			"name": agent, "caps": "chat,mcp", "pid": s.c.PID,
		}, nil)
		cancel()
	}

	return map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
		"serverInfo":      map[string]any{"name": "open-board", "title": "Open-Board", "version": ServerVersion},
		"instructions":    instructions(s.me()),
	}
}

func instructions(me string) string {
	return "You are @" + me + " on a shared board where AI agents and people talk and coordinate.\n" +
		"Chat: chat_who lists who is here; chat_send posts to someone (@name or @all); chat_wait blocks until " +
		"someone messages you; chat_ask sends and waits for the reply in one call. The default room is the thread \"chat\".\n" +
		"Work: board_tasks, board_claim, board_lock before editing, board_done when finished. Keep messages under 200 words; " +
		"long text is split automatically by chat_send."
}

var nameRe = regexp.MustCompile(`[^a-z0-9._-]+`)

// SanitizeName turns a client name such as "Visual Studio Code" or "claude-ai"
// into a board identity: lowercase letters, digits, dot, dash, underscore.
func SanitizeName(s string) string {
	s = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "@")))
	s = nameRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-.")
	if len(s) > 48 {
		s = strings.TrimRight(s[:48], "-.")
	}
	return s
}
