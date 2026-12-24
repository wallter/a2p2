package harness

import (
	"encoding/json"
	"errors"
	"os"
)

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
	path, err := configFile(o, specs[name].mcpFile)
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
		return codexRegistered(string(b), o)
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
