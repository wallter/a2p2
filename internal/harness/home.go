// The a2p2 home that a registered MCP server has to be told. Codex, Hermes and
// OpenCode's background service do not hand it the person's A2P2_HOME, so it
// would use the default home, which is another identity (docs/HARNESSES.md).

package harness

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

var errOtherHome = errors.New("the entry is for another a2p2 home")

// namedHome is dir as an entry writes it: absolute, and "" for the default home.
func namedHome(o Options, dir string) string {
	if dir == "" {
		return ""
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if home, err := o.home(); err == nil && dir == filepath.Join(home, ".a2p2") {
		return ""
	}
	return dir
}

// otherHome is the home an entry has to name, or "" if it has to name none.
func otherHome(o Options) string {
	if o.HomeDir != "" { // as envOr: then the environment is not the person's
		return ""
	}
	return namedHome(o, os.Getenv("A2P2_HOME"))
}

// checkPinnedMCP is checkMCPCommand for an entry that has to name the home.
func checkPinnedMCP(o Options, command string, startsMCP, disabled bool, named string) (bool, string, error) {
	found, command, err := checkMCPCommand(o, command, startsMCP, disabled)
	if err == nil && command == o.Binary && namedHome(o, named) != otherHome(o) {
		or := func(dir string) string {
			if dir == "" {
				return "the default"
			}
			return dir
		}
		err = fmt.Errorf("%w: %s, and here it is %s", errOtherHome, or(namedHome(o, named)), or(otherHome(o)))
	}
	return found, command, err
}
