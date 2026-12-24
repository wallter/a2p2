package harness

import (
	"os"
	"path/filepath"
	"strings"
)

var piServers = jsonServers{
	at: []string{"mcpServers"},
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
	return piServers.find(b, o)
}

// dropPiSkill removes the skill that a2p2 gave Pi before Pi had MCP, with its
// record. It returns what it did, or "".
func dropPiSkill(o Options) (string, error) {
	path, err := piFile(o, "skills", "a2p2", "SKILL.md")
	if err != nil {
		return "", err
	}
	b, ok, err := readMaybe(path)
	if err != nil || !ok || !strings.Contains(string(b), pluginMark) {
		return "", err
	}
	rep := prefixed(o.DryRun, "remove the skill of an earlier a2p2: "+path)
	if o.DryRun {
		return rep, nil
	}
	if err := os.Remove(path); err != nil {
		return "", err
	}
	_ = os.Remove(path + newSuffix)
	_ = os.Remove(filepath.Dir(path)) // fails if the person put something there
	if rec, err := loadRecord("pi", o); err != nil || rec == nil || filepath.Base(rec.File) != "SKILL.md" {
		return rep, err
	}
	return rep, dropRecord("pi", o)
}
