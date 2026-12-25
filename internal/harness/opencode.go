package harness

import (
	"bytes"
	"path/filepath"

	"github.com/wallter/a2p2/internal/core"
)

var opencodeServers = jsonServers{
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
	path:   func(o Options) (string, error) { return opencodeFile(o, "opencode.json") },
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
		if found, command, err := opencodeServers.find(stripJSONC(b), o); found || err != nil {
			return found, command, err
		}
	}
	return false, "", nil
}

func stripJSONC(b []byte) []byte {
	var out []byte
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case c == '"':
			j := i + 1
			for j < len(b) && b[j] != '"' {
				if b[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(b) {
				j = len(b) - 1
			}
			out = append(out, b[i:j+1]...)
			i = j
		case c == '/' && i+1 < len(b) && b[i+1] == '/':
			for i < len(b) && b[i] != '\n' {
				i++
			}
			i--
		case c == '/' && i+1 < len(b) && b[i+1] == '*':
			end := bytes.Index(b[i+2:], []byte("*/"))
			if end < 0 {
				return out
			}
			i += end + 3
		case c == '}' || c == ']':
			k := len(out) - 1
			for k >= 0 && (out[k] == ' ' || out[k] == '\t' || out[k] == '\n' || out[k] == '\r') {
				k--
			}
			if k >= 0 && out[k] == ',' {
				out = append(out[:k], out[k+1:]...)
			}
			out = append(out, c)
		default:
			out = append(out, c)
		}
	}
	return out
}
