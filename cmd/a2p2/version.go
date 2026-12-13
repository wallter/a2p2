package main

import (
	"runtime/debug"
	"strconv"
	"strings"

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
		return cmp, head + ": the daemon is newer. Install the newer a2p2, or run a2p2 stop to start this one."
	}
	return cmp, head + ": they differ. Run a2p2 stop to start this one."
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
