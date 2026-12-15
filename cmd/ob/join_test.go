package main

import (
	"net/http/httptest"
	"testing"

	"github.com/Yash-Awasthi/open-board/pkg/api"
)

func TestJoinDoesNotRegisterItsOwnShortLivedPID(t *testing.T) {
	store, err := api.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ts := httptest.NewServer(api.NewServer(store, "default").Handler(nil))
	defer ts.Close()

	g := global{server: ts.URL, channel: "default"}
	if code := cmdJoin(g, []string{"--name", "codex"}); code != 0 {
		t.Fatalf("join exited %d", code)
	}
	d, err := store.Get("default")
	if err != nil {
		t.Fatal(err)
	}
	a, err := d.GetAgent("codex")
	if err != nil {
		t.Fatal(err)
	}
	if a.PID != 0 {
		t.Fatalf("join registered pid %d; the CLI exits at once, so the agent would show as gone", a.PID)
	}
}
