package harness

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/wallter/a2p2/internal/core"
)

var opencodeServers = jsonServers{
	name:   "opencode",
	at:     []string{"mcp", "servers"},
	old:    []string{"mcp"},
	envKey: "environment",
	entry: func(o Options) map[string]any {
		e := map[string]any{"type": "local", "command": []any{o.Binary, "mcp", "--harness", "opencode"}}
		if h := otherHome(o); h != "" {
			e["environment"] = map[string]any{"A2P2_HOME": h}
		}
		return e
	},
}

var opencodeAdapter = fileAdapter{
	cli:    "opencode",
	path:   opencodeSettings,
	what:   "MCP server",
	add:    opencodeServers.add,
	del:    opencodeServers.del,
	prior:  opencodeServers.prior,
	put:    opencodeServers.put,
	empty:  opencodeServers.empty,
	same:   same,
	find:   opencodeFind,
	plugin: []pluginFile{{"opencode/index.js", "plugins/a2p2/index.js"}, {"opencode/tui.js", "plugins/a2p2/tui.js"}},
	notes: []string{restartNote,
		"tool approval: a2p2 approves none, but OpenCode's default agent runs every tool, a2p2's send included, without asking; its \"permission\" setting decides"},
}

func opencodeFile(o Options, file string) (string, error) {
	dir, err := envOr(o, "XDG_CONFIG_HOME", ".config")
	return filepath.Join(dir, "opencode", file), err
}

// opencodeSettings is the file a2p2 edits: the one its record names, else
// opencode.json, or opencode.jsonc where only that is there.
func opencodeSettings(o Options) (string, error) {
	main, err := opencodeFile(o, "opencode.json")
	if err != nil {
		return "", err
	}
	other := main + "c"
	there := func(p string) bool {
		_, err := os.Stat(p)
		return err == nil
	}
	rec, err := loadRecord("opencode", o)
	if err != nil {
		return "", err
	}
	for _, p := range []string{main, other} {
		real, err := resolve(p)
		if rec != nil && err == nil && rec.File == real && there(p) {
			return p, nil
		}
	}
	if !there(main) && there(other) {
		return other, nil
	}
	return main, nil
}

func encodeJSON(v any) []byte {
	b, _ := core.MarshalJSONIndentNoEscape(v)
	return b
}

func opencodeFind(o Options) (bool, string, error) {
	for _, f := range []string{"opencode.json", "opencode.jsonc"} {
		path, err := opencodeFile(o, f)
		if err != nil {
			return false, "", err
		}
		b, _, err := readMaybe(path)
		if err != nil {
			return false, "", err
		}
		found, command, err := opencodeServers.find(b, o)
		if err != nil {
			err = fmt.Errorf("%s: %w", path, err)
		}
		if found || err != nil {
			return found, command, err
		}
	}
	return false, "", nil
}
