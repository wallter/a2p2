package main

// The arguments of a2p2 install and uninstall, and the report they print.

import (
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/wallter/a2p2/internal/harness"
)

// installArgs reads install and uninstall arguments: the harness name and
// its flags, in either order.
func installArgs(fs *flag.FlagSet, name string, args []string) (string, harness.Options, error) {
	onStop := fs.Bool("on-stop", false, "also check for mail when the agent finishes a turn (may start another turn)")
	dry := fs.Bool("dry-run", false, "show what would change")
	if err := fs.Parse(permute(fs, args)); err != nil || fs.NArg() != 1 {
		return "", harness.Options{}, usagef("a2p2 %s <%s> [--on-stop] [--dry-run]", name, strings.Join(harness.Names, "|"))
	}
	return fs.Arg(0), harness.Options{OnStop: *onStop, DryRun: *dry}, nil
}

// printReport prints an install or uninstall report as whole lines.
func printReport(w io.Writer, report string) {
	if report == "" {
		return
	}
	if !strings.HasSuffix(report, "\n") {
		report += "\n"
	}
	fmt.Fprint(w, report)
}
