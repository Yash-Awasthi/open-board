package web

import (
	"bytes"
	"testing"
)

func TestPagesShareTheDesignSystem(t *testing.T) {
	if len(UICSS) == 0 || len(UIJS) == 0 {
		t.Fatal("ui.css and ui.js must be embedded")
	}
	for name, page := range map[string][]byte{"index.html": IndexHTML, "chat.html": ChatHTML} {
		for _, ref := range []string{`href="/assets/ui.css"`, `src="/assets/ui.js"`} {
			if !bytes.Contains(page, []byte(ref)) {
				t.Errorf("%s does not load %s", name, ref)
			}
		}
	}
	if !bytes.Contains(UIJS, []byte("window.Board")) {
		t.Error("ui.js must expose window.Board")
	}
}
