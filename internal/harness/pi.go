package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var piServers = jsonServers{
	name: "pi",
	at:   []string{"mcpServers"},
	entry: func(o Options) map[string]any {
		return map[string]any{"command": o.Binary, "args": []any{"mcp", "--harness", "pi"}}
	},
}

var piAdapter = fileAdapter{
	cli:    "pi",
	path:   func(o Options) (string, error) { return piFile(o, "mcp.json") },
	what:   "MCP server",
	add:    piServers.add,
	del:    piServers.del,
	prior:  piServers.prior,
	put:    piServers.put,
	empty:  piServers.empty,
	same:   same,
	find:   piFind,
	plugin: []pluginFile{{"pi/a2p2.js", "extensions/a2p2.js"}},
	notes:  []string{restartNote, "tool approval: Pi runs every tool, a2p2's send included, without asking"},
}

func piFile(o Options, name ...string) (string, error) {
	dir, err := envOr(o, "PI_CODING_AGENT_DIR", ".pi", "agent")
	return filepath.Join(append([]string{dir}, name...)...), err
}

func piFind(o Options) (bool, string, error) {
	path, err := piFile(o, "mcp.json")
	if err != nil {
		return false, "", err
	}
	b, _, err := readMaybe(path)
	if err != nil {
		return false, "", err
	}
	found, command, err := piServers.find(b, o)
	if err != nil {
		err = fmt.Errorf("%s: %w", path, err)
	}
	return found, command, err
}

// ofPiSkill reports whether a record is that of the skill that a2p2 gave Pi
// before Pi had MCP. An install starts a new record then.
func ofPiSkill(r *record) bool {
	return r != nil && r.Harness == "pi" && filepath.Base(r.File) == "SKILL.md"
}

// dropPiSkill removes that skill, once its replacement is in. It returns what
// it did, or "".
func dropPiSkill(o Options) (string, error) {
	path, err := piFile(o, "skills", "a2p2", "SKILL.md")
	if err != nil {
		return "", err
	}
	b, ok, err := readMaybe(path)
	if err != nil || !ok || !strings.Contains(string(b), pluginMark) {
		return "", err
	}
	if !o.DryRun {
		if err := os.Remove(path); err != nil {
			return "", err
		}
		_ = os.Remove(path + newSuffix)
		_ = os.Remove(filepath.Dir(path)) // fails if the person put something there
	}
	return "\n" + prefixed(o.DryRun, "remove the skill of an earlier a2p2: "+path), nil
}
