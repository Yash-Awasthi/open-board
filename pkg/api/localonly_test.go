package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLocalOnlyRefusesWebPages(t *testing.T) {
	var reached int
	h := localOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached++
		w.WriteHeader(http.StatusOK)
	}))
	body := `{"name":"x","command":"calc.exe"}`
	cases := []struct {
		name, host, origin, site string
		want                     int
	}{
		{"cli on loopback", "127.0.0.1:4100", "", "", http.StatusOK},
		{"localhost", "localhost:4100", "", "", http.StatusOK},
		{"ipv6 loopback", "[::1]:4100", "", "", http.StatusOK},
		{"own dashboard", "127.0.0.1:4100", "http://127.0.0.1:4100", "same-origin", http.StatusOK},
		{"cross-site form post", "127.0.0.1:4100", "https://evil.example", "cross-site", http.StatusForbidden},
		{"foreign origin only", "127.0.0.1:4100", "https://evil.example", "", http.StatusForbidden},
		{"dns rebinding", "evil.example:4100", "", "", http.StatusForbidden},
		{"rebinding with own-looking origin", "evil.example:4100", "http://evil.example:4100", "same-origin", http.StatusForbidden},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/api/connectors", strings.NewReader(body))
			r.Host = c.host
			r.Header.Set("Content-Type", "text/plain")
			if c.origin != "" {
				r.Header.Set("Origin", c.origin)
			}
			if c.site != "" {
				r.Header.Set("Sec-Fetch-Site", c.site)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != c.want {
				t.Fatalf("got %d, want %d", w.Code, c.want)
			}
		})
	}
	if reached != 4 {
		t.Fatalf("handler reached %d times, want 4", reached)
	}
}

func TestLocalOnlyLeavesMCPToItsOwnCheck(t *testing.T) {
	h := localOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	r := httptest.NewRequest(http.MethodPost, "/mcp/token/agent", nil)
	r.Host = "board.example.com"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusTeapot {
		t.Fatalf("/mcp was filtered: %d", w.Code)
	}
}
