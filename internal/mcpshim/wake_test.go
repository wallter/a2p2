package mcpshim

import (
	"strings"
	"testing"
)

// The advice on being woken names this agent's own label, and is given only
// where a background command's end was seen to start a turn.
//
// Requirements: A1
func TestWhoamiSaysHowToBeWokenOnlyWhereItWorks(t *testing.T) {
	how := wakeHint("claude", "api-work@1a2b3c4d")
	if !strings.Contains(how, "a2p2 inbox --as api-work --peek --wait 43200.") {
		t.Fatalf("%q", how)
	}
	for _, h := range []string{"codex", "agy", "opencode", ""} {
		if how := wakeHint(h, "x@1a2b3c4d"); how != "" {
			t.Errorf("%s: %q", h, how)
		}
	}
}
