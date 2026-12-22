package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
)

// waits are the commands that wait for mail, all under one rule for a daemon
// that is stopped or replaced. A --watch is not among them: it never gives up.
func waits(root string) map[string][]string {
	return map[string][]string{
		"wait":                {"wait", "--as", "bob", "--wait", "3600"},
		"wait --print":        {"wait", "--as", "bob", "--print", "--settle", "1", "--wait", "3600"},
		"inbox --wait":        {"inbox", "--as", "bob", "--wait", "3600"},
		"short inbox --wait":  {"inbox", "--as", "bob", "--wait", "60"},
		"inbox --peek --wait": {"inbox", "--as", "bob", "--peek", "--wait", "3600"},
		"two rooms":           {"inbox", "--as", "bob", "--room", "local", "--room", "team", "--wait", "3600"},
		"thread":              {"inbox", "--as", "bob", "--peek", "--thread", root, "--wait", "3600"},
	}
}

func eachWait(t *testing.T, gone time.Duration, away func(t *testing.T, d *daemonForCLI, r *waitRun)) {
	t.Parallel()
	for name := range waits("") {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := newDaemonForCLI(t)
			d.pace = shortTurns(time.Second, 10*time.Millisecond, gone)
			registerBob(t, d)
			root := d.mailBob(t, "alice", "root")
			if _, _, err := d.run(t, false, "", "inbox", "--as", "bob"); err != nil {
				t.Fatal(err)
			}
			args := waits(root)[name]
			r := d.runBackground(t, args[0], args[1:]...)
			d.untilListening(t, "bob")
			d.stopLocalAPI(t)
			away(t, d, r)
		})
	}
}

func TestEveryWaitEndsWithExitSevenSoonAfterTheDaemonIsStopped(t *testing.T) {
	eachWait(t, 200*time.Millisecond, func(t *testing.T, d *daemonForCLI, r *waitRun) {
		r.finished(t)
		if exitStatus(r.err) != exitDaemonUpgraded || !strings.Contains(r.err.Error(), "run the same command again: it starts the daemon") {
			t.Errorf("exit %d: %v", exitStatus(r.err), r.err)
		}
	})
}

func TestEveryWaitEndsWithExitSevenWhenAnotherVersionComesBack(t *testing.T) {
	eachWait(t, 20*time.Second, func(t *testing.T, d *daemonForCLI, r *waitRun) {
		d.h = localapi.Handler(d.s, localapi.Info{Version: "t-next"})
		d.startLocalAPI(t)
		r.finished(t)
		if !errors.Is(r.err, errDaemonUpgraded) || r.out != "" {
			t.Errorf("exit %d, printed %q: %v", exitStatus(r.err), r.out, r.err)
		}
	})
}

func TestEveryWaitGoesOnWhenTheSameVersionComesBack(t *testing.T) {
	eachWait(t, 20*time.Second, func(t *testing.T, d *daemonForCLI, r *waitRun) {
		time.Sleep(50 * time.Millisecond)
		d.startLocalAPI(t)
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", "after the restart")
		r.finished(t)
		if r.err != nil || r.out == "" {
			t.Errorf("%q %v", r.out, r.err)
		}
	})
}

func TestAWaitWhoseDaemonNeverStartsGivesUpWithExitTwo(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	d.pace = shortTurns(time.Second, 10*time.Millisecond, 100*time.Millisecond)
	d.stopLocalAPI(t)
	r := d.runBackground(t, "wait", "--as", "bob", "--wait", "3600")
	r.finished(t)
	if exitStatus(r.err) != 2 {
		t.Fatalf("exit %d: %v", exitStatus(r.err), r.err)
	}
}

// The daemon was replaced between two calls: nothing failed to connect, and
// the new one refuses the call.
func TestAWaitRefusedByAReplacementItNeverSawArriveEndsWithExitSeven(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	guard := &versionGuard{cl: d.cl}
	if err := guard.check(t.Context()); err != nil {
		t.Fatal(err)
	}
	guard.base = "another build|" + localapi.Prefix
	_, err := guard.CallRaw(t.Context(), "no_such_call", struct{}{}, &struct{}{})
	if exitStatus(err) != exitDaemonUpgraded {
		t.Fatalf("exit %d: %v", exitStatus(err), err)
	}
}
