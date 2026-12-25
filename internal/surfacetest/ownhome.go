package surfacetest

import (
	"fmt"
	"os"
	"path/filepath"
)

// OwnHome gives this test process the empty folder home as its home and takes
// the variables away that name another place. A daemon lists the open sessions of
// the agent programs it finds there: without this, a test would ask those that
// the person who runs it works with. The caches of go stay, for tests that build.
func OwnHome(home string) error {
	set := map[string]string{"HOME": home, "USERPROFILE": home}
	if cache, err := os.UserCacheDir(); err == nil && os.Getenv("GOCACHE") == "" {
		set["GOCACHE"] = filepath.Join(cache, "go-build")
	}
	if was, err := os.UserHomeDir(); err == nil && os.Getenv("GOPATH") == "" {
		set["GOPATH"] = filepath.Join(was, "go")
	}
	for name, value := range set {
		if err := os.Setenv(name, value); err != nil {
			return err
		}
	}
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "HERMES_HOME", "PI_CODING_AGENT_DIR"} {
		if err := os.Unsetenv(name); err != nil {
			return err
		}
	}
	return nil
}

// InOwnHome runs the tests of a package, m.Run, in a new empty home.
func InOwnHome(run func() int) int {
	home, err := os.MkdirTemp(SockTemp(), "a2p2h")
	if err == nil {
		defer os.RemoveAll(home)
		err = OwnHome(home)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return run()
}
