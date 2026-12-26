// How this program starts the a2p2 that is now installed in its place: a wait
// and an MCP server outlive an upgrade that way.

package main

import (
	"os"
	"os/exec"
	"path/filepath"

	"github.com/wallter/a2p2/internal/mcpshim"
)

// startedAs is the full path of the command this process was started by, its
// links not followed: os.Executable on Linux names the old file after a link
// was moved to a new version.
func startedAs(arg0 string) string {
	path, err := exec.LookPath(arg0)
	if err == nil {
		path, err = filepath.Abs(path)
	}
	if err != nil {
		path, _ = os.Executable()
	}
	return path
}

// mcpProgram is this program as its MCP server needs it.
func mcpProgram(home string) mcpshim.Program {
	p := mcpshim.Program{Home: home, Version: version, Command: startedAs(os.Args[0])}
	if replaces {
		p.Replace = func() error { return startAgain(p.Command, append([]string{p.Command}, os.Args[1:]...)) }
	}
	return p
}
