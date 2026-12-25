package harness

import (
	"strings"
)

func isCodexA2P2Header(l string) bool {
	t := tomlHeaderName(l)
	return t == codexTable || strings.HasPrefix(t, "[mcp_servers.a2p2.")
}

func codexTables(s string) (rest, table string) {
	var keep, ours []string
	in := false
	lines := strings.SplitAfter(s, "\n")
	kind := tomlLines(lines)
	for i, l := range lines {
		if kind[i] == tomlHeader {
			in = isCodexA2P2Header(l)
		}
		switch {
		case in:
			ours = append(ours, l)
		default:
			keep = append(keep, l)
		}
	}
	return strings.Join(keep, ""), strings.Join(ours, "")
}

var codexSpec = spec{
	name:    "codex",
	file:    []string{".codex", "hooks.json"},
	mcpFile: []string{".codex", "config.toml"},
	envFlag: "--env",
	first:   "UserPromptSubmit",
	wake:    []string{"Stop"},
}

const codexTable = "[mcp_servers.a2p2]"

func codexConfig(o Options) (string, error) {
	return configFile(o, codexSpec.mcpFile)
}

const codexByHand = "tool approval: a2p2 approves none; Codex's own rules decide which a2p2 tools ask first. " +
	"To run them without a prompt, set default_tools_approval_mode = \"approve\" under " + codexTable + " in %s (change that key if the table already has it; a second one makes the file invalid)"

func tomlStartsMCP(value string, rest []string) bool {
	v, ok := strings.CutPrefix(strings.TrimSpace(value), "[")
	if !ok {
		return false
	}
	for {
		v = strings.TrimSpace(v)
		if v != "" && !strings.HasPrefix(v, "#") {
			break
		}
		if len(rest) == 0 {
			return false
		}
		v, rest = rest[0], rest[1:]
	}
	if !strings.HasPrefix(v, `"`) && !strings.HasPrefix(v, "'") {
		return false
	}
	first, ok := tomlValue(v)
	return ok && first == "mcp"
}

// codexRegistered reads the a2p2 table of config.toml.
func codexRegistered(config string, o Options) (found bool, command string, err error) {
	lines := strings.Split(config, "\n")
	kind := tomlLines(lines)
	for i, l := range lines {
		if kind[i] != tomlHeader || tomlHeaderName(l) != codexTable {
			continue
		}
		var startsMCP, disabled bool
		for j := i + 1; j < len(lines); j++ {
			x := strings.TrimSpace(lines[j])
			if kind[j] == tomlHeader {
				break
			}
			if kind[j] == tomlInside {
				continue
			}
			if key, v, ok := tomlKey(x); ok && len(key) == 1 {
				switch key[0] {
				case "command":
					command, _ = tomlValue(v)
				case "args":
					startsMCP = tomlStartsMCP(v, lines[j+1:])
				case "enabled":
					raw, _, _ := strings.Cut(v, "#")
					disabled = strings.TrimSpace(raw) == "false"
				}
			}
		}
		return checkPinnedMCP(o, command, startsMCP, disabled, codexEntryHome(lines, kind))
	}
	return false, "", nil
}

// codexEntryHome reads A2P2_HOME from the a2p2 entry: in its env table, which
// codex mcp add writes, or in an env key of the entry itself.
func codexEntryHome(lines []string, kind []int) (home string) {
	table := ""
	for i, l := range lines {
		if kind[i] == tomlHeader {
			table = tomlHeaderName(l)
		}
		key, v, ok := tomlKey(strings.TrimSpace(l))
		if kind[i] != tomlPlain || !ok {
			continue
		}
		switch path := strings.Join(key, "."); {
		case table == "[mcp_servers.a2p2.env]" && path == "A2P2_HOME", table == codexTable && path == "env.A2P2_HOME":
			home, _ = tomlValue(v)
		case table == codexTable && path == "env":
			if at := strings.Index(v, "A2P2_HOME"); at >= 0 {
				_, val, _ := strings.Cut(v[at:], "=")
				home, _ = tomlValue(val)
			}
		}
	}
	return home
}
