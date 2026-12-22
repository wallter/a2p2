package harness

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestTheDryRunShowsTheHookEntriesItWouldWrite(t *testing.T) {
	for _, name := range hookNames {
		o, _ := setup(t)
		o.Run, o.DryRun = fakeCLI(o.HomeDir), true
		rep, err := Install(name, o)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if add := "would run: " + specs[name].cli + " mcp add "; !strings.Contains(rep, add) || !strings.Contains(rep, " mcp --harness "+name) {
			t.Errorf("%s: no command:\n%s", name, rep)
		}
		if wakes := strings.Contains(rep, `starts a new one when mail arrives ("wake": "off"`); wakes != (name == "claude") {
			t.Errorf("%s: what wakes:\n%s", name, rep)
		}
		o.DryRun = false
		if _, err := Install(name, o); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		b, err := os.ReadFile(hookPath(name, o))
		if err != nil {
			t.Fatal(err)
		}
		var doc any
		if err := json.Unmarshal(b, &doc); err != nil {
			t.Fatal(err)
		}
		events := []string{specs[name].first}
		if name == "claude" {
			events = append(events, "Stop")
		}
		for _, event := range events {
			_, line, found := strings.Cut(rep, "\n  "+event+": ")
			line, _, _ = strings.Cut(line, "\n")
			var want any
			if !found || json.Unmarshal([]byte(line), &want) != nil || !holds(doc, want) {
				t.Errorf("%s %s: %q is not in %s", name, event, line, b)
			}
		}
	}
}

// holds reports whether want is doc or is somewhere inside it.
func holds(doc, want any) bool {
	if reflect.DeepEqual(doc, want) {
		return true
	}
	switch d := doc.(type) {
	case map[string]any:
		for _, v := range d {
			if holds(v, want) {
				return true
			}
		}
	case []any:
		for _, v := range d {
			if holds(v, want) {
				return true
			}
		}
	}
	return false
}
