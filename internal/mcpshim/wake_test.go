package mcpshim

import (
	"encoding/json"
	"strings"
	"testing"
)

// Requirements: A1
func TestWhoamiSaysHowToBeWokenOnlyWhereItWorks(t *testing.T) {
	c := startDaemon(t)
	for _, h := range []string{"claude", "codex", "agy", "opencode", ""} {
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
		if present != (h == "claude") || present && !strings.Contains(how, "a2p2 inbox --as "+label+" --peek --wait 43200.") {
			t.Errorf("%q: wake %v (present %v)", h, wake, present)
		}
	}
}
