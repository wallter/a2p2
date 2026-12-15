package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func init() {
	version = resolveVersion(version, debug.ReadBuildInfo)
	localapi.Program = version // named when a daemon of another API refuses (D91)
}

// resolveVersion keeps a version given by -ldflags. Without one (a plain
// `go install github.com/wallter/a2p2/cmd/a2p2@v1.2.3` or `go build`), it
// is the module version the go command recorded in the binary: the tag
// for an installed release, a pseudo-version for a commit.
func resolveVersion(ldflags string, read func() (*debug.BuildInfo, bool)) string {
	if ldflags != "dev" {
		return ldflags
	}
	if bi, ok := read(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return ldflags
}

// versionCmd never starts the daemon. This matters during an upgrade,
// when the binary being inspected may be about to replace the old one.
func versionCmd(c *cmd, args []string, w io.Writer) error {
	running := c.fs.Bool("daemon", false, "compare with the running daemon without starting it")
	if err := c.fs.Parse(args); err != nil {
		return errUsage
	}
	if c.fs.NArg() != 0 {
		return usagef("a2p2 version: takes no arguments")
	}
	if !*running {
		if *c.json {
			return writeJSON(w, localapi.VersionResp{Version: version})
		}
		_, err := fmt.Fprintln(w, "a2p2", node.EscapeDisplay(version))
		return err
	}
	v, err := runningVersion(c.ctx, c.home)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
			return errors.New("no daemon listening in this a2p2 home. The version check did not start one")
		}
		return fmt.Errorf("cannot read running daemon version: %w", err)
	}
	if *c.json {
		return writeJSON(w, struct {
			Version string `json:"version"`
			Daemon  string `json:"daemon_version"`
			Same    bool   `json:"same_version"`
		}{version, v, version == v})
	}
	match := "different versions"
	if version == v {
		match = "same version"
	}
	_, err = fmt.Fprintf(w, "a2p2   %s\ndaemon %s (%s)\n", node.EscapeDisplay(version), node.EscapeDisplay(v), match)
	return err
}

func runningVersion(ctx context.Context, home string) (string, error) {
	if err := daemon.CheckHome(home); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return daemon.Client(home).DaemonVersion(ctx)
}

// daemonVersionNote compares the running daemon's version with this
// binary's. line is empty when they are the same or the daemon did not
// report one. cmp is -1 when the daemon is older, 1 when it is newer and 0
// when they differ in a way that cannot be ordered (a development build).
func daemonVersionNote(daemon, binary string) (cmp int, line string) {
	if daemon == "" || daemon == binary {
		return 0, ""
	}
	d, dok := versionCore(daemon)
	b, bok := versionCore(binary)
	if dok && bok {
		for i := range d {
			if d[i] != b[i] {
				cmp = -1
				if d[i] > b[i] {
					cmp = 1
				}
				break
			}
		}
	}
	head := "The running a2p2 daemon is " + node.EscapeDisplay(daemon) + " and this a2p2 is " + binary
	switch cmp {
	case -1:
		return cmp, head + ": the daemon is older. Run a2p2 stop to start this one."
	case 1:
		return cmp, head + ": the daemon is newer. Update the CLI to match the daemon."
	}
	return cmp, head + ": they differ. Check which build you want to run before restarting."
}

// versionCore reads the three numbers of vMAJOR.MINOR.PATCH, ignoring any
// pre-release or build suffix.
func versionCore(v string) (n [3]int, ok bool) {
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return n, false
	}
	for i, p := range parts {
		x, err := strconv.Atoi(p)
		if err != nil || x < 0 {
			return n, false
		}
		n[i] = x
	}
	return n, true
}
