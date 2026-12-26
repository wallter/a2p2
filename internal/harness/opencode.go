package harness

import (
	"fmt"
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
	add:    opencodeServers.add,
	del:    opencodeServers.del,
	prior:  opencodeServers.prior,
	put:    opencodeServers.put,
	empty:  opencodeServers.empty,
	same:   same,
	find:   opencodeFind,
	also:   opencodeFiles,
	in:     opencodeServers.find,
	plugin: []pluginFile{{"opencode/index.js", "plugins/a2p2/index.js"}, {"opencode/tui.js", "plugins/a2p2/tui.js"}},
	notes:  []string{"tool approval: a2p2 approves none, but OpenCode's default agent runs every tool, a2p2's send included, without asking; its \"permission\" setting decides"},
}

func opencodeFile(o Options, file string) (string, error) {
	dir, err := envOr(o, "XDG_CONFIG_HOME", ".config")
	return filepath.Join(dir, "opencode", file), err
}

// opencodeFiles are the settings files OpenCode reads.
func opencodeFiles(o Options) ([]string, error) {
	main, err := opencodeFile(o, "opencode.json")
	return []string{main, main + "c"}, err
}

// opencodeSettings is the file a2p2 edits: the one its record names, else the
// one with an entry named a2p2, else opencode.json, or opencode.jsonc where only
// that is there.
func opencodeSettings(o Options) (string, error) {
	main, err := opencodeFile(o, "opencode.json")
	if err != nil {
		return "", err
	}
	other := main + "c"
	rec, err := loadRecord("opencode", o)
	if err != nil {
		return "", err
	}
	var there, entry []string
	for _, p := range []string{main, other} {
		b, ok, err := readMaybe(p)
		if err != nil {
			return "", err
		}
		if !ok {
			continue
		}
		there = append(there, p)
		if real, err := resolve(p); rec != nil && err == nil && rec.File == real {
			return p, nil
		}
		if found, _, _ := opencodeServers.find(b, o); found {
			entry = append(entry, p)
		}
	}
	switch {
	case len(entry) > 0:
		return entry[0], nil
	case len(there) > 0:
		return there[0], nil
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
