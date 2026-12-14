package mcpshim

import (
	"encoding/json"
	"strings"
	"testing"
)

// Requirements: A1
func TestWhoamiSaysHowToWaitForMailPerHarness(t *testing.T) {
	c := startDaemon(t)
	for _, h := range []string{"claude", "codex", "agy", "opencode", "hermes", "pi", ""} {
		cs := connectAs(t, c, h, "api work") // registered as api-work
		var who map[string]any
		if err := json.Unmarshal([]byte(ok(t, cs, "whoami", nil)), &who); err != nil {
			t.Fatal(err)
		}
		id, _ := who["agent"].(string)
		label, _, found := strings.Cut(id, "@")
		if !found || label != "api-work" {
			t.Fatalf("%q registered as %q", h, id)
		}
		wake, present := who["wake"]
		how, _ := wake.(string)
		switch h {
		case "agy":
			if !present || !strings.Contains(how, "If your shell tells you when a background command ends") || !strings.Contains(how, "call inbox between steps") ||
				!strings.Contains(how, "`a2p2 wait --as api-work`") || len(how) > 400 {
				t.Errorf("%q: wake %q", h, how)
			}
		case "codex":
			if !present || !strings.Contains(how, "only if a watcher service runs `a2p2 wait --as api-work`") || !strings.Contains(how, "call inbox between steps") || len(how) > 330 {
				t.Errorf("%q: wake %q", h, how)
			}
		case "claude":
			if !present || !strings.Contains(how, "run `a2p2 wait --as api-work` in the background") || !strings.Contains(how, "exit 3: run it again") ||
				!strings.Contains(how, "Never run a plain `a2p2 inbox`") || len(how) > 320 {
				t.Errorf("%q: wake %q", h, how)
			}
		case "opencode", "hermes", "pi":
			if !present || !strings.Contains(how, "Nothing wakes you") || !strings.Contains(how, "call it between steps") {
				t.Errorf("%q: wake %q", h, how)
			}
		default:
			if present {
				t.Errorf("%q: unexpected wake %q", h, how)
			}
		}
	}
}
