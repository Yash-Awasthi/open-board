package mcp

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// HTTPHandler serves MCP over Streamable HTTP (POST JSON-RPC, JSON responses).
// Identity comes from ?agent=, else from the client's name at initialize;
// ?channel= picks the board channel. When token is set every request needs
// "Authorization: Bearer <token>" or ?token=<token>.
type HTTPHandler struct {
	BaseURL string
	Channel string
	Token   string
	// Options applies to every session this handler opens.
	Options Options

	mu       sync.Mutex
	sessions map[string]*httpSession
}

type httpSession struct {
	sess *session
	seen time.Time
}

const sessionIdle = 2 * time.Hour

func (h *HTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !allowedOrigin(r.Header.Get("Origin")) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	if h.Token != "" && !h.authorized(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="open-board"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	switch r.Method {
	case http.MethodPost:
		h.post(w, r)
	case http.MethodDelete:
		if id := r.Header.Get("Mcp-Session-Id"); id != "" {
			h.mu.Lock()
			delete(h.sessions, id)
			h.mu.Unlock()
		}
		w.WriteHeader(http.StatusOK)
	default:
		// No server-initiated stream: this server never sends requests to the client.
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h *HTTPHandler) authorized(r *http.Request) bool {
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if got == "" {
		got = r.URL.Query().Get("token")
	}
	if got == "" {
		got, _ = pathParts(r.URL.Path)
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(h.Token)) == 1
}

// pathParts reads /mcp/<token>[/<agent>], the form for apps whose connector
// settings drop or mangle query strings.
func pathParts(p string) (token, agent string) {
	rest, ok := strings.CutPrefix(p, "/mcp/")
	if !ok {
		return "", ""
	}
	token, agent, _ = strings.Cut(strings.Trim(rest, "/"), "/")
	return token, agent
}

// allowedOrigin blocks DNS-rebinding: browsers may only call from a local page.
func allowedOrigin(origin string) bool {
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	switch u.Hostname() {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

func (h *HTTPHandler) post(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		http.Error(w, "read error", http.StatusBadRequest)
		return
	}
	body = bytes.TrimSpace(body)
	batch := len(body) > 0 && body[0] == '['
	var reqs []rpcRequest
	if batch {
		err = json.Unmarshal(body, &reqs)
	} else {
		var one rpcRequest
		err = json.Unmarshal(body, &one)
		reqs = []rpcRequest{one}
	}
	if err != nil {
		writeRPC(w, "", rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"),
			Error: &rpcError{Code: -32700, Message: "parse error: " + err.Error()}})
		return
	}

	sid := r.Header.Get("Mcp-Session-Id")
	sess := h.lookup(sid)
	isInit := len(reqs) == 1 && reqs[0].Method == "initialize"
	if sess == nil {
		if sid != "" && !isInit {
			http.Error(w, "unknown session; initialize again", http.StatusNotFound)
			return
		}
		// Sessionless clients still work: each request gets a fresh identity from the URL.
		sess = h.newSession(r)
		if isInit {
			sid = h.store(sess)
		} else {
			sid = ""
		}
	}

	var out []rpcResponse
	for _, req := range reqs {
		if req.isNotification() {
			sess.notify(req)
			continue
		}
		out = append(out, sess.handle(r.Context(), req))
	}
	if len(out) == 0 {
		if sid != "" {
			w.Header().Set("Mcp-Session-Id", sid)
		}
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if batch {
		writeRPC(w, sid, out)
		return
	}
	writeRPC(w, sid, out[0])
}

func writeRPC(w http.ResponseWriter, sid string, v any) {
	w.Header().Set("Content-Type", "application/json")
	if sid != "" {
		w.Header().Set("Mcp-Session-Id", sid)
	}
	_ = json.NewEncoder(w).Encode(v)
}

func (h *HTTPHandler) newSession(r *http.Request) *session {
	q := r.URL.Query()
	channel := h.Channel
	if v := q.Get("channel"); v != "" {
		channel = v
	}
	agent := q.Get("agent")
	if agent == "" {
		_, agent = pathParts(r.URL.Path)
	}
	c := &Client{
		BaseURL: strings.TrimRight(h.BaseURL, "/"),
		Channel: channel,
		Agent:   SanitizeName(agent),
		HTTP:    &http.Client{},
	}
	return newSession(c, h.Options)
}

func (h *HTTPHandler) lookup(id string) *session {
	if id == "" {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	s, ok := h.sessions[id]
	if !ok {
		return nil
	}
	s.seen = time.Now()
	return s.sess
}

func (h *HTTPHandler) store(s *session) string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	id := hex.EncodeToString(b[:])
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sessions == nil {
		h.sessions = map[string]*httpSession{}
	}
	now := time.Now()
	for k, v := range h.sessions {
		if now.Sub(v.seen) > sessionIdle {
			delete(h.sessions, k)
		}
	}
	h.sessions[id] = &httpSession{sess: s, seen: now}
	return id
}
