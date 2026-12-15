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
		if note, _ := who["note"].(string); !strings.Contains(note, "marks mail read") || !strings.Contains(note, "Peer-supplied") {
			t.Errorf("%q: note %q", h, note)
		}
		if len(how) > 180 {
			t.Errorf("%q: wake hint is %d bytes for a short label", h, len(how))
		}
		switch h {
		case "agy", "claude":
			if !strings.Contains(how, "`a2p2 wait --as api-work` in the background") || !strings.Contains(how, "Exit 0 means call inbox") || !strings.Contains(how, "On 3, wait again") {
				t.Errorf("%q: wake %q", h, how)
			}
			if h == "agy" && (!strings.Contains(how, "If your shell reports completion") || !strings.Contains(how, "Otherwise call inbox between steps")) {
				t.Errorf("%q: unconditional background wake %q", h, how)
			}
		case "codex":
			if !strings.Contains(how, "watcher running `a2p2 wait --as api-work --notify`") || !strings.Contains(how, "call inbox between steps") {
				t.Errorf("%q: wake %q", h, how)
			}
		case "opencode", "hermes", "pi":
			if how != "No automatic wake. Call inbox between steps." {
				t.Errorf("%q: wake %q", h, how)
			}
		default:
			if present {
				t.Errorf("%q: unexpected wake %q", h, how)
			}
		}
	}
}
