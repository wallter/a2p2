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
	writeFile(t, p2, `{"mcp":[]}`)
	if _, err := Install("opencode", o2); err == nil {
		t.Fatal("mcp that is not an object accepted")
	}
}

func TestOpenCodeUninstallCleansBothOfItsSettingsFiles(t *testing.T) {
	const ours = `"a2p2":{"type":"local","command":["/opt/a2p2","mcp","--harness","opencode"]}`
	entry := func(more, servers string) string { return "{" + more + `"mcp":{"servers":{` + servers + `}}}` }
	for _, recorded := range []bool{true, false} {
		o, _ := setup(t)
		main := adapterPath(t, "opencode", o)
		if recorded {
			must(Install("opencode", o))
		} else {
			writeFile(t, main, entry(`"theme":"x",`, ours))
		}
		const mine = "\n  // mine\n  \"n\":1,"
		writeFile(t, main+"c", entry(mine, ours+`,"other":{"type":"local"}`))
		o.DryRun = true
		if rep := must(Uninstall("opencode", o)); strings.Count(rep, "would remove MCP server") != 2 || !strings.Contains(readString(t, main+"c"), "/opt/a2p2") {
			t.Fatalf("recorded=%v: dry run: %s", recorded, rep)
		}
		o.DryRun = false
		rep := must(Uninstall("opencode", o))
		if got := readString(t, main+"c"); got != entry(mine, `"other":{"type":"local"}`) || !strings.Contains(rep, "remove MCP server from "+main+"c") {
			t.Errorf("recorded=%v: %s\n%s", recorded, got, rep)
		}
		if b, _ := os.ReadFile(main); strings.Contains(string(b), "a2p2") {
			t.Errorf("recorded=%v: %s", recorded, b)
		}
	}

	// An entry that runs something else is the person's, and it is named.
	o, _ := setup(t)
	main := adapterPath(t, "opencode", o)
	must(Install("opencode", o))
	other := entry("", `"a2p2":{"type":"local","command":["/x/mine"]}`)
	writeFile(t, main+"c", other)
	if rep := must(Uninstall("opencode", o)); readString(t, main+"c") != other || !strings.Contains(rep, "kept the entry named a2p2 in "+main+"c") {
		t.Errorf("%s", rep)
	}
}
