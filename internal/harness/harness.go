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
	if a, ok := adapters[name]; ok {
		return a.uninstall(name, o)
	}
	h, err := loadHooks(name, o)
	if err != nil {
		return "", err
	}
	rec, err := loadRecord(name, o)
	if err != nil {
		return "", err
	}
	if rec == nil {
		return noRecord(name, o), nil
	}
	if _, err := resolve(h.path); err != nil {
		return "", err
	}
	expected, err := configFile(o, mcpFiles[name])
	if err != nil {
		return "", err
	}
	if err := rec.check(expected, o); err != nil {
		return "", err
	}

	p := prefix(o)
	var changed []string
	for _, ev := range hookEvents(h.spec) {
		c, err := h.place(name, ev, false, o)
		if err != nil {
			return "", err
		}
		if c {
			changed = append(changed, ev)
		}
	}
	var rep []string
	if len(changed) == 0 {
		rep = append(rep, "no a2p2 hooks found in "+h.path)
	} else {
		if !o.DryRun {
			if err := h.write(false); err != nil {
				return "", err
			}
		}
		rep = append(rep, fmt.Sprintf("%sremove hook(s) %s from %s", p, strings.Join(changed, ", "), h.path))
	}
	more, err := h.restore(o.DryRun)
	if err != nil {
		return "", err
	}
	rep = append(rep, more...)
	cli := h.spec.cli
	var mcp []string
	if _, err := o.lookPath(cli); err != nil {
		mcp = append(mcp, cli+" is not on PATH; skipped mcp remove. The install record is kept: run uninstall again once "+cli+" is back")
		return strings.Join(append(rep, mcp...), "\n"), nil
	}
	remove := cli + " " + strings.Join(mcpRemove(name), " ")
	mcp = append(mcp, p+"unregister MCP server: "+remove)
	if !o.DryRun {
		if err := o.run(cli, mcpRemove(name)...); err != nil {
			mcp = append(mcp, "mcp remove reported: "+err.Error())

			still, _, rerr := registered(name, o)
			switch {
			case still:
				mcp = append(mcp, "the a2p2 MCP server is still registered with "+name+
					". The install record is kept: run uninstall again once "+remove+" works")
				return strings.Join(append(rep, mcp...), "\n"), nil
			case rerr != nil:
				return strings.Join(append(rep, mcp...), "\n"), fmt.Errorf("could not read whether a2p2 is still registered with %s (%w); "+
					"the install record is kept: run uninstall again", name, rerr)
			}
		}
	}
	if rec.Had {
		mcp = append(mcp, p+"put back the entry named a2p2 that install replaced, in "+rec.File)
		if !o.DryRun {
			if err := putBackCLIEntry(name, rec); err != nil {
				return strings.Join(append(rep, mcp...), "\n"), err
			}
		}
	}
	if !o.DryRun {
		if err := dropRecord(name, o); err != nil {
			return strings.Join(append(rep, mcp...), "\n"), err
		}
	}
	return strings.Join(append(rep, mcp...), "\n"), nil
}

func prefixed(dry bool, s string) string {
	if dry {
		return "would " + s
	}
	return s
}
