package main

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func doctor(c *cmd, args []string) error {
	wait := c.fs.Int("wait", 0, "instead of checking, wait up to this many seconds (at most 120) for something that needs you")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	if c.fs.NArg() > 0 {
		return usagef("a2p2 doctor [--wait SECONDS]: takes no arguments")
	}
	if c.flagSet("wait") {
		waitMS, err := waitSeconds(*wait)
		if err != nil {
			return err
		}
		checks, _, err := alertChecks(c, waitMS, nil)
		if err != nil {
			return err
		}
		if len(checks) == 0 {
			checks = []harness.Check{{Name: "waiting for you", OK: true, Info: "nothing"}}
		}
		return c.printChecks(c.stdout(), checks, "")
	}
	exe, _ := os.Executable()
	return runDoctor(c, c.stdout(), harness.Options{Binary: exe})
}

func noHarnessHint() string {
	return "No harness is connected. Run: a2p2 install " + harness.Names[0] +
		" (or " + strings.Join(harness.Names[1:], ", ") + "), then a2p2 doctor again."
}

func quarantineChecks(st localapi.Status) []harness.Check {
	var out []harness.Check
	for _, q := range st.Quarantined {
		out = append(out, harness.Check{Name: "room " + display.EscapeDisplay(q.Label) + " (" + short(q.ID) + ")",
			Info: node.QuarantineText + " (" + display.EscapeDisplay(q.Reason) + ")",
			Fix:  node.QuarantineFix(q.ID, q.ID == st.Local)})
	}
	return out
}

func openFilesCheck(f localapi.OpenFiles) harness.Check {
	ch := harness.Check{Name: "daemon open files", OK: true, Info: fmt.Sprintf("%d open, soft limit %d", f.Used, f.Limit)}
	if f.Exhausted == "system" {
		ch.Info = "warning: system-wide open-file limit reached"
		ch.Fix = "check open file usage across the host"
		return ch
	}
	if f.Exhausted != "" {
		ch.Info = fmt.Sprintf("limit reached (soft limit %d)", f.Limit)
	}
	free := f.Limit - min(f.Used, f.Limit)
	if f.Exhausted != "" || free <= f.Limit/5 || free < 32 {
		ch.Info = "warning: " + ch.Info
		ch.Fix = "close unused watchers or raise the open-file limit for the daemon and restart it"
	}
	return ch
}

func runDoctor(c *cmd, w io.Writer, o harness.Options) error {
	checks := []harness.Check{}
	add := func(name string, err error, info, fix string) {
		ch := harness.Check{Name: name, OK: err == nil, Info: info}
		if err != nil {
			ch.Info, ch.Fix = display.EscapeDisplay(err.Error()), fix
			if localapi.IsVersion(err) && strings.Contains(err.Error(), "a2p2 stop") {
				ch.Fix = "a2p2 stop"
			}
		}
		checks = append(checks, ch)
	}
	homeErr := daemon.PrepareHome(c.home)
	add("state directory", homeErr, c.home, "fix the permissions shown above")

	var warns []harness.Check
	for _, w := range homeWarnings(c.home) {
		warns = append(warns, harness.Check{Name: "state directory", OK: true, Info: "warning: " + display.EscapeDisplay(w)})
	}
	if homeErr != nil {

		checks = append(checks, harness.Check{Name: "daemon", Info: "not checked: fix the state directory first"})
	} else {
		cl, err := c.client()
		add("daemon", err, "running", "see "+filepath.Join(c.home, "daemon.log"))
		if err == nil {
			var st localapi.Status
			err = cl.Call(c.ctx, "status", localapi.StatusReq{OpenFiles: true}, &st)
			add("local API", err, fmt.Sprintf("machine %s, %d room(s), %d agent(s)", machineShown(st.Node, st.IDShared), len(st.Rooms), len(st.Agents)), "")
			if err == nil {
				alerts, n, err := alertChecks(c, 0, &st)
				add("waiting for you", err, fmt.Sprintf("%d thing(s)", n), "")
				warns = append(warns, alerts...)
				if f := st.Storage; f != nil {
					add("database", errors.New(f.Text+" (since "+clock(f.Since)+")"), "", f.Fix)
				} else if st.Database > 0 {
					add("database", nil, display.FormatBytes(st.Database), "")
				}
				if st.OpenFiles != nil {
					checks = append(checks, openFilesCheck(*st.OpenFiles))
				}
				warns = append(warns, staleChecks(c.ctx, o.Binary, c.home, time.Now())...)
				if cmp, line := daemonVersionNote(st.Version, version); cmp < 0 {
					checks = append(checks, harness.Check{Name: "daemon version", Info: line, Fix: "a2p2 stop"})
				} else if line != "" {
					warns = append(warns, harness.Check{Name: "daemon version", OK: true, Info: "warning: " + line})
				}
			}
			if u := st.Unattended; u != nil {
				warns = append(warns, harness.Check{Name: "person", OK: true, Info: "warning: " + personUseText(*u)})
			}
			for _, l := range joiningLines(st) {
				warns = append(warns, harness.Check{Name: "joining", OK: true, Info: "warning: " + l})
			}
			state := st.Network.State
			if st.Network.Applied != "" {
				state = st.Network.Applied
			}
			if len(st.Listen) > 0 {
				add("network", nil, "reachable at "+escapeAll(st.Listen, ", "), "")
			} else if state == node.NetworkOutbound {
				add("network", nil, "outbound only: connects to members, accepts no incoming connections; invite and approve joins from an admin that listens", "")
			} else {
				add("network", nil, "off: this machine only (a2p2 net on to enable)", "")
			}
			if st.Door != nil && st.Door.Fault != "" {
				warns = append(warns, doorCheck(*st.Door))
			}
			checks = append(checks, quarantineChecks(st)...)
			for _, p := range st.Peers {
				info := "heard from at " + clock(p.LastHeard)
				if p.LastHeard == "" {
					info = "not heard from in this run"
				}
				if h := heldText(p.Held); h != "" {
					info += "; " + h
				}
				if p.NoAnswer != nil {
					info = "warning: " + p.NoAnswer.Text
				}
				if p.OtherVersion {
					info = "warning: " + node.OtherVersionText(cmp.Or(p.Name, machineShown(p.Node, p.IDShared)))
				}
				add("machine "+display.EscapeDisplay(p.Name)+" ("+machineShown(p.Node, p.IDShared)+")", nil, info, "")
			}
		}
	}
	if cfg, err := daemon.LoadConfig(c.home); err != nil {
		o.Wake = daemon.WakeOff // as the hook takes it
	} else {
		o.Wake = cfg.Wake
	}
	hs := harness.Doctor(o)
	if says, ok := daemon.UpgradeCopy(c.home); ok {
		checks = append(checks, harness.Check{Name: "upgrade copy", OK: true, Info: display.EscapeDisplay(says)})
	}
	checks = append(checks, warns...)
	checks = append(checks, hs...)
	hint := ""
	if !harness.AnyConnected(hs) {
		hint = noHarnessHint()
	}
	return c.printChecks(w, checks, hint)
}

// printChecks prints the lines, then hint, and fails if any line did. Those
// are printed last and named by the error.
func (c *cmd) printChecks(w io.Writer, checks []harness.Check, hint string) error {
	failed := func(ch harness.Check) bool { return !ch.OK && ch.Status == "" }
	var bad []string
	for _, ch := range checks {
		if failed(ch) {
			bad = append(bad, ch.Name)
		}
	}
	if *c.json {
		if err := writeJSON(w, checks); err != nil {
			return err
		}
	} else {
		out := bufio.NewWriter(w)
		slices.SortStableFunc(checks, func(a, b harness.Check) int {
			switch {
			case failed(a) == failed(b):
				return 0
			case failed(a):
				return 1
			}
			return -1
		})
		for _, ch := range checks {
			mark := "ok  "
			switch {
			case ch.Status == harness.StatusNo:
				mark = "no  "
			case ch.Status == harness.StatusNotChecked:
				mark = "skip"
			case !ch.OK:
				mark = "FAIL"
			case strings.HasPrefix(ch.Info, "warning: "):
				mark = "warn"
			}
			fmt.Fprintf(out, "%s  %-28s %s\n", mark, ch.Name, ch.Info)
			if ch.Fix != "" {
				fmt.Fprintf(out, "      fix: %s\n", ch.Fix)
			}
		}
		if hint != "" {
			fmt.Fprintln(out, hint)
		}
		if err := out.Flush(); err != nil {
			return err
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("%d check(s) failed: %s", len(bad), strings.Join(bad, ", "))
	}
	return nil
}
