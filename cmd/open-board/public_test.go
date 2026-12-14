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
