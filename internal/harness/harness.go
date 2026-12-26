package harness

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/wallter/a2p2/internal/daemon"
)

var Names = append(append([]string{}, hookNames...), "opencode", "hermes", "pi")

var hookNames = []string{"claude", "codex", "agy"}

type Options struct {
	HomeDir  string
	Binary   string
	DryRun   bool
	Run      func(name string, args ...string) error
	LookPath func(file string) (string, error)
	StateDir string
	Dir      string      // whose project settings apply (default: the current one)
	Wake     daemon.Wake // config.json's wake, for Doctor
}

// LinedError is an error whose line breaks are its own, such as those of what
// a harness program printed, and stay lines when it is shown.
type LinedError struct{ error }

func (e LinedError) Unwrap() error { return e.error }

// Lines keeps the line breaks of err.
func Lines(err error) error { return LinedError{err} }

var goos = runtime.GOOS

var errHarnessWindows = errors.New("harnesses are not supported on Windows: a2p2 installs, uninstalls and checks none there")

func (o Options) lookPath(f string) (string, error) {
	if o.LookPath != nil {
		return o.LookPath(f)
	}
	return exec.LookPath(f)
}

func (o Options) run(name string, args ...string) error {
	if o.Run != nil {
		return o.Run(name, args...)
	}
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (o Options) home() (string, error) {
	if o.HomeDir != "" {
		return o.HomeDir, nil
	}
	return os.UserHomeDir()
}

func prefix(o Options) string {
	if o.DryRun {
		return "would "
	}
	return ""
}

func Install(name string, o Options) (string, error) {
	if goos == "windows" {
		return "", errHarnessWindows
	}
	warn, err := checkBinary(o)
	if err != nil {
		return "", err
	}
	var rep string
	if a, ok := adapters[name]; ok {
		if rep, err = a.install(name, o); err == nil && name == "pi" {
			var old string
			old, err = dropPiSkill(o)
			rep += old
		}
	} else {
		rep, err = installHooked(name, o)
	}
	if warn != "" {
		rep = strings.TrimPrefix(rep+"\n"+warn, "\n")
	}
	return rep, err
}

func Uninstall(name string, o Options) (string, error) {
	if goos == "windows" {
		return "", errHarnessWindows
	}
	rep, _, err := uninstall(name, o)
	if rep == "" && err == nil {
		rep = "nothing of a2p2 found for " + name + ": nothing to remove"
	}
	return rep, err
}

func prefixed(dry bool, s string) string {
	if dry {
		return "would " + s
	}
	return s
}
