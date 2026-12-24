package harness

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const opencodeJSONC = `{
  // the user's own file, which OpenCode created
  "$schema": "https://opencode.ai/config.json",
  "mcp": {"other": {"type": "local", "command": ["x"],},},
}
`

func TestOpenCodeInstallSetsOnlyItsOwnServer(t *testing.T) {
	o, _ := setup(t)
	seedFile(t, "opencode", o)
	p := adapterPath(t, "opencode", o)
	if _, err := Install("opencode", o); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"theme": "dark", "n": 1.5, "mcp": map[string]any{
		"other":   map[string]any{"type": "remote", "url": "https://x"},
		"servers": map[string]any{"a2p2": map[string]any{"type": "local", "command": []any{"/opt/a2p2", "mcp", "--harness", "opencode"}}},
	}}
	if got := readJSON(t, p); !reflect.DeepEqual(got, want) {
		t.Fatalf("opencode.json = %v", got)
	}
	if b, _ := os.ReadFile(filepath.Join(filepath.Dir(p), "opencode.jsonc")); string(b) != opencodeJSONC {
		t.Fatalf("opencode.jsonc changed: %s", b)
	}
	o.Binary = "/new/a2p2"
	Install("opencode", o)
	if b, _ := os.ReadFile(p); strings.Count(string(b), "a2p2") != 2 || !strings.Contains(string(b), "/new/a2p2") {
		t.Fatalf("stale entry not replaced once: %s", b)
	}

	o2, _ := setup(t)
	p2 := adapterPath(t, "opencode", o2)
	writeFile(t, p2, "{ // mine\n}")
	if _, err := Install("opencode", o2); err == nil || !strings.Contains(err.Error(), "not a plain JSON") {
		t.Fatalf("err = %v", err)
	}
	if b, _ := os.ReadFile(p2); string(b) != "{ // mine\n}" {
		t.Fatalf("modified: %s", b)
	}
	writeFile(t, p2, `{"mcp":[]}`)
	if _, err := Install("opencode", o2); err == nil {
		t.Fatal("mcp that is not an object accepted")
	}
}
