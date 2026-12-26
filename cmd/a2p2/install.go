package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/harness"
)

var executablePath = os.Executable

type installReport struct {
	Action  string `json:"action"`
	Harness string `json:"harness"`
	DryRun  bool   `json:"dry_run"`
	Report  string `json:"report"`
	Error   string `json:"error,omitempty"`
	Code    string `json:"code,omitempty"`
}

func installArgs(fs *flag.FlagSet, name string, args []string) (string, harness.Options, error) {
	dry := fs.Bool("dry-run", false, "show what would change")
	if err := fs.Parse(permute(fs, args)); err != nil || fs.NArg() != 1 {
		return "", harness.Options{}, usagef("a2p2 %s <%s> [--dry-run] [--json]", name, strings.Join(harness.Names, "|"))
	}
	if !slices.Contains(harness.Names, fs.Arg(0)) {
		return "", harness.Options{}, usagef("unknown harness %q: one of %s", fs.Arg(0), strings.Join(harness.Names, ", "))
	}
	return fs.Arg(0), harness.Options{DryRun: *dry}, nil
}

func runInstall(c *cmd, name string, args []string, fn func(string, harness.Options) (string, error)) error {
	target, o, err := installArgs(c.fs, name, args)
	if err != nil {
		return err
	}
	if o.Binary, err = executablePath(); err != nil {
		return err
	}
	report, err := fn(target, o)
	if err != nil {
		switch {
		case report == "":
		case !*c.json:
			_ = printReport(c.stdout(), report)
		case writeJSON(c.stdout(), installReport{Action: name, Harness: target, DryRun: o.DryRun, Report: report,
			Error: err.Error(), Code: errorCode(err)}) == nil:
			return reported{err}
		}
		return err
	}
	if *c.json {
		return writeJSON(c.stdout(), installReport{Action: name, Harness: target, DryRun: o.DryRun, Report: report})
	}
	if err := printReport(c.stdout(), report); err != nil {
		return err
	}
	switch {
	case o.DryRun:
		_, err = fmt.Fprintf(c.stdout(), "Nothing was changed. To apply: a2p2 %s %s\n", name, target)
	case name == "install":
		_, err = fmt.Fprintf(c.stdout(), "Next: open a new %s session so it loads the a2p2 tools. a2p2 doctor checks the setup.\n", target)
	}
	return err
}

func printReport(w io.Writer, report string) error {
	if report == "" {
		return nil
	}
	if !strings.HasSuffix(report, "\n") {
		report += "\n"
	}
	_, err := fmt.Fprint(w, report)
	return err
}
