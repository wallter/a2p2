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

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/mcpshim"
	"github.com/wallter/a2p2/internal/store"
)

func init() {
	version = resolveVersion(version, debug.ReadBuildInfo)
	localapi.Program = version
}

func resolveVersion(ldflags string, read func() (*debug.BuildInfo, bool)) string {
	if ldflags != "dev" {
		return ldflags
	}
	if bi, ok := read(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return ldflags
}

func versionCmd(c *cmd, args []string, w io.Writer) error {
	check := c.fs.Bool("check-schema", false, "report the home's database schema without starting or migrating it; exit 1 if this build cannot use it")
	running := c.fs.Bool("daemon", false, "compare with the running daemon without starting it")
	if err := c.fs.Parse(args); err != nil {
		return errUsage
	}
	if c.fs.NArg() != 0 {
		return usagef("a2p2 version: takes no arguments")
	}
	report := struct {
		Version   string              `json:"version"`
		Handover  int                 `json:"mcp_handover"`
		Daemon    string              `json:"daemon_version,omitempty"`
		Same      *bool               `json:"same_version,omitempty"`
		DaemonAPI int                 `json:"daemon_api,omitempty"`
		Schema    *store.SchemaReport `json:"schema,omitempty"`
	}{Version: version, Handover: mcpshim.HandoverFormat}
	if *running {
		var v localapi.VersionResp
		err := c.probeDaemon(func(ctx context.Context, cl *localapi.Client) error {
			var err error
			v, err = cl.DaemonVersion(ctx)
			return err
		})
		if err != nil {
			return fmt.Errorf("cannot read running daemon version: %w", err)
		}
		same := version == v.Version
		report.Daemon, report.Same = v.Version, &same
		report.DaemonAPI = v.API
	}
	if *check {
		info, err := daemon.InspectSchema(c.home)
		switch {
		case errors.Is(err, os.ErrNotExist): // no database yet
		case err != nil:
			return fmt.Errorf("cannot read home schema: %w", err)
		case info.Version < info.Oldest || info.Version > info.Latest:
			why := store.ErrNewSchema
			if info.Version < info.Oldest {
				why = store.ErrOldSchema
			}
			return fmt.Errorf("home schema %d is outside this build's range of %d to %d: %w. To try this build beside it, set both A2P2_HOME and A2P2_INSTALL_DIR to new directories", info.Version, info.Oldest, info.Latest, why)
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
		fmt.Fprintf(&out, "a2p2   %s\ndaemon %s (%s)\n", display.EscapeDisplay(version), display.EscapeDisplay(report.Daemon), match)
	} else {
		fmt.Fprintln(&out, "a2p2", display.EscapeDisplay(version))
	}
	if r := report.Schema; r != nil {
		fmt.Fprintf(&out, "schema %d (%s, this build supports %d to %d)\n", r.Version, strings.ReplaceAll(r.Status, "_", " "), r.Oldest, r.Latest)
		if r.Status == "migration_required" {
			fmt.Fprintln(&out, "Starting the new daemon will migrate the database; it keeps a copy of the old one first. To copy the whole home: a2p2 backup.")
		}
	}
	if *check && report.Schema == nil {
		fmt.Fprintln(&out, "schema absent (no database to migrate)")
	}
	_, err := io.WriteString(w, out.String())
	return err
}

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
	head := "The running a2p2 daemon is " + display.EscapeDisplay(daemon) + " and this a2p2 is " + binary
	switch cmp {
	case -1:
		return cmp, head + ": the daemon is older. Run a2p2 stop to start this one."
	case 1:
		return cmp, head + ": the daemon is newer. Update the CLI to match the daemon."
	}
	return cmp, head + ": they differ. Check which build you want to run before restarting."
}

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
