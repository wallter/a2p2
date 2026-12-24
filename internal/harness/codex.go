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
		return checkMCPCommand(o, command, startsMCP, disabled)
	}
	return false, "", nil
}
