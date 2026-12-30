package mcpshim

import (
	"strings"
	"testing"
)

func TestAntigravityNamedWhoamiExplainsShellAndHookBinding(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	agy := serveTest(t, newShim(c, "agy", "", "/work/shared").server("v0"))
	codex := serveTest(t, newShim(c, "codex", "", "/work/shared").server("v0"))
	if got := ok(t, agy, "whoami", nil); strings.Contains(got, "ANTIGRAVITY_CONVERSATION_ID") {
		t.Fatalf("unnamed Antigravity whoami: %s", got)
	}
	got := ok(t, agy, "whoami", map[string]any{"name": "agy-reviewer"})
	for _, want := range []string{`"agent":"agy-reviewer@`, "ANTIGRAVITY_CONVERSATION_ID",
		"a2p2 whoami --name agy-reviewer", "give the shell and hook the same name", "use --as agy-reviewer"} {
		if !strings.Contains(got, want) {
			t.Errorf("named Antigravity whoami lacks %q: %s", want, got)
		}
	}
	if got := ok(t, codex, "whoami", map[string]any{"name": "codex-reviewer"}); strings.Contains(got, "ANTIGRAVITY_CONVERSATION_ID") {
		t.Fatalf("named Codex whoami: %s", got)
	}
}
