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
	"github.com/wallter/a2p2/internal/store"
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
	schema := c.fs.Bool("schema", false, "check the existing home schema without starting or migrating it")
	check := c.fs.Bool("check-schema", false, "exit 1 if an existing database schema is unreadable or unsupported")
	running := c.fs.Bool("daemon", false, "compare with the running daemon without starting it")
	if err := c.fs.Parse(args); err != nil {
		return errUsage
	}
	if c.fs.NArg() != 0 {
		return usagef("a2p2 version: takes no arguments")
	}
	if *check && *schema {
		return usagef("choose --schema to inspect or --check-schema to check compatibility")
	}
	report := struct {
		Version        string              `json:"version"`
		Daemon         string              `json:"daemon_version,omitempty"`
		Same           *bool               `json:"same_version,omitempty"`
		DaemonAPI      string              `json:"daemon_api_prefix,omitempty"`
		DaemonFeatures []string            `json:"daemon_features,omitzero"`
		Schema         *store.SchemaReport `json:"schema,omitempty"`
	}{Version: version}
	if *running {
		v, err := runningVersion(c.ctx, c.home)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
				return errors.New("no daemon listening in this a2p2 home. The version check did not start one")
			}
			return fmt.Errorf("cannot read running daemon version: %w", err)
		}
		same := version == v.Version
		report.Daemon, report.Same = v.Version, &same
		report.DaemonAPI, report.DaemonFeatures = v.APIPrefix, v.Features
	}
	if *schema || *check {
		info, err := daemon.InspectSchema(c.home)
		switch {
		case *check && errors.Is(err, os.ErrNotExist):
			// A fresh install has nothing to migrate. Never create a home here.
		case err != nil:
			return fmt.Errorf("cannot read home schema: %w", err)
		case *check && (info.Version < info.Oldest || info.Version > info.Latest):
			return fmt.Errorf("home schema %d is outside this build's range of %d to %d. Keep using a compatible build with this home", info.Version, info.Oldest, info.Latest)
		default:
			report.Schema = &info
		}
	}
	if *c.json {
		return writeJSON(w, report)
	}
	var out strings.Builder
	if *running {
		match := "different versions"
		if *report.Same {
			match = "same version"
		}
		fmt.Fprintf(&out, "a2p2   %s\ndaemon %s (%s)\n", node.EscapeDisplay(version), node.EscapeDisplay(report.Daemon), match)
	} else {
		fmt.Fprintln(&out, "a2p2", node.EscapeDisplay(version))
	}
	if r := report.Schema; r != nil {
		fmt.Fprintf(&out, "schema %d (%s, this build supports %d to %d)\n", r.Version, strings.ReplaceAll(r.Status, "_", " "), r.Oldest, r.Latest)
	}
	if *check && report.Schema == nil {
		fmt.Fprintln(&out, "schema absent (no database to migrate)")
	}
	_, err := io.WriteString(w, out.String())
	return err
}

func runningVersion(ctx context.Context, home string) (localapi.VersionResp, error) {
	if err := daemon.CheckHome(home); err != nil {
		return localapi.VersionResp{}, err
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
