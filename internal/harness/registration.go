package harness

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
)

var mcpFiles = map[string][]string{
	"claude": {".claude.json"},
	"codex":  {".codex", "config.toml"},
	"agy":    {".gemini", "config", "mcp_config.json"},
}

func checkMCPCommand(o Options, command string, startsMCP, disabled bool) (bool, string, error) {
	if disabled {
		return true, command, errDisabled
	}
	if command == o.Binary && !startsMCP {
		return true, command, errMCPArgs
	}
	return true, command, nil
}

var (
	errDisabled = errors.New("the a2p2 MCP server is disabled")
	errMCPArgs  = errors.New("the first argument must be the mcp subcommand")
)

func registered(name string, o Options) (found bool, command string, err error) {
	path, err := configFile(o, mcpFiles[name])
	if err != nil {
		return false, "", err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, "", nil
	}
	if err != nil {
		return false, "", err
	}
	if name == "codex" {
		lines := strings.Split(string(b), "\n")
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
	var doc struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return false, "", err
	}
	raw, ok := doc.MCPServers["a2p2"]
	if !ok {
		return false, "", nil
	}
	var server struct {
		Command  string   `json:"command"`
		Args     []string `json:"args"`
		Disabled bool     `json:"disabled"`
	}
	if err := json.Unmarshal(raw, &server); err != nil {
		return true, "", err
	}
	return checkMCPCommand(o, server.Command, len(server.Args) > 0 && server.Args[0] == "mcp", server.Disabled)
}
