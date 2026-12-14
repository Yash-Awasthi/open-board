package main

import "testing"

func TestPublicTokenIsCreatedOnceAndReused(t *testing.T) {
	dir := t.TempDir()
	first, err := publicToken(dir, "")
	if err != nil || len(first) < 32 {
		t.Fatalf("token %q, err %v", first, err)
	}
	second, err := publicToken(dir, "")
	if err != nil || second != first {
		t.Fatalf("saved token was not reused: %q vs %q", second, first)
	}
	if got, _ := publicToken(dir, "explicit"); got != "explicit" {
		t.Fatalf("explicit token should win, got %q", got)
	}
}

func TestUpStateRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if s := readUpState(dir); s.ServePID != 0 || s.PublicURL != "" {
		t.Fatalf("missing state should be empty: %+v", s)
	}
	want := upState{Dir: dir, Port: 4100, PublicPort: 4101, ServePID: 12, TunnelPID: 34, Tunnel: "quick", PublicURL: "https://x.trycloudflare.com"}
	if err := writeUpState(dir, want); err != nil {
		t.Fatal(err)
	}
	if got := readUpState(dir); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestUpRejectsBadTunnelFlags(t *testing.T) {
	g := global{channel: "default"}
	if code := cmdUp(g, []string{"--tunnel", "bogus", "--dir", t.TempDir()}); code != 2 {
		t.Fatalf("unknown tunnel kind should be misuse, got %d", code)
	}
	if code := cmdUp(g, []string{"--tunnel", "named", "--dir", t.TempDir()}); code != 2 {
		t.Fatalf("named tunnel without --hostname should be misuse, got %d", code)
	}
	if code := cmdUp(g, []string{"--tunnel", "ngrok", "--hostname", "", "--dir", t.TempDir()}); code != 2 {
		t.Fatalf("ngrok tunnel without --hostname should be misuse, got %d", code)
	}
}

func TestDownWithNothingRunning(t *testing.T) {
	if code := cmdDown(global{}, []string{"--dir", t.TempDir()}); code != 0 {
		t.Fatalf("down with nothing running should succeed, got %d", code)
	}
}

func TestQuickURLPattern(t *testing.T) {
	log := "INF |  https://lower-receptors-asked-checks.trycloudflare.com  |"
	if got := string(quickURL.Find([]byte(log))); got != "https://lower-receptors-asked-checks.trycloudflare.com" {
		t.Fatalf("got %q", got)
	}
}
