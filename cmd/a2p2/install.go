package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/daemon"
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
	// Delete is what uninstall --all leaves for the person to delete.
	Delete []string `json:"delete,omitempty"`
}

// installArgs returns the harness named, or "" for uninstall --all.
func installArgs(fs *flag.FlagSet, name string, args []string) (string, harness.Options, error) {
	dry := fs.Bool("dry-run", false, "show what would change")
	all := new(bool)
	if name == "uninstall" {
		all = fs.Bool("all", false, "every harness, then stop the daemon")
	}
	if err := fs.Parse(permute(fs, args)); err != nil || *all != (fs.NArg() == 0) || fs.NArg() > 1 {
		return "", harness.Options{}, usagef("%s", installSynopsis(name))
	}
	if !*all && !slices.Contains(harness.Names, fs.Arg(0)) {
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
	if target == "" {
		return uninstallAll(c, o)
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

// uninstallAll takes a2p2 out of every harness and stops the daemon. It names
// the program and the home, and deletes neither.
func uninstallAll(c *cmd, o harness.Options) error {
	report, failed := harness.UninstallAll(o)
	stopped, err := stopForUninstall(c, o.DryRun)
	if err != nil {
		stopped = "the daemon did not stop: " + err.Error()
		failed = errors.Join(failed, err)
	}
	report = strings.TrimPrefix(report+"\n"+stopped, "\n")
	out := installReport{Action: "uninstall", Harness: "all", DryRun: o.DryRun, Report: report}
	_, homeErr := os.Stat(c.home)
	switch {
	case failed != nil:
		out.Error, out.Code = failed.Error(), errorCode(failed)
	case homeErr == nil:
		out.Delete = []string{o.Binary, c.home}
	default:
		out.Delete = []string{o.Binary}
	}
	if *c.json {
		if err := writeJSON(c.stdout(), out); err != nil {
			return err
		}
		if failed != nil {
			return reported{failed}
		}
		return nil
	}
	if failed != nil {
		_ = printReport(c.stdout(), report)
		return harness.Lines(failed)
	}
	report += "\nLeft for you to delete (a2p2 deletes neither):\n  " + o.Binary + "\n      the program"
	if homeErr == nil {
		report += "\n  " + c.home + "\n      this computer's key, rooms, messages and files; deleting it cannot be undone"
	}
	report += "\nBefore that, close open agent sessions (their a2p2 server starts the daemon again),\n" +
		"and disable the service if you made one: https://github.com/wallter/a2p2/blob/main/docs/INSTALL.md#removing-a2p2"
	if o.DryRun {
		report += "\nNothing was changed. To apply: a2p2 uninstall --all"
	}
	return printReport(c.stdout(), report)
}

func stopForUninstall(c *cmd, dry bool) (string, error) {
	ended := daemon.ForgetCrash
	if dry {
		ended = func(home string) bool { return daemon.WaitStopped(home, 0) }
	}
	cl, runs := daemonThere(c, ended)
	switch {
	case !runs:
		return "no daemon is running", nil
	case dry:
		return "would stop the daemon", nil
	}
	return "stopped the daemon", stopDaemon(c, cl)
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
