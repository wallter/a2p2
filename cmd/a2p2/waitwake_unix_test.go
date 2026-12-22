//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAnAdapterNeverRunsWhileTheReplacementDaemonsVersionCannotBeVerified(t *testing.T) {
	t.Parallel()
	d, f := newFlakyDaemon(t)
	d.pace = shortTurns(time.Second, 20*time.Millisecond, 5*time.Second)
	registerBob(t, d)
	marker := filepath.Join(t.TempDir(), "ran")
	adapter := wakeAdapter(t, `touch "`+marker+`"`)
	r := d.runBackground(t, "wait", "--as", "bob", "--notify-to", adapter, "--wait", "10")
	d.untilListening(t, "bob")
	d.stopLocalAPI(t)
	f.versionDown.Store(true)
	time.Sleep(100 * time.Millisecond)
	d.startLocalAPI(t)
	d.mailBob(t, "alice", "after the restart")
	time.Sleep(800 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the adapter ran before the daemon's version was verified")
	}
	f.version.Store("t-next")
	f.versionDown.Store(false)
	r.finished(t)
	if exitStatus(r.err) != exitDaemonUpgraded {
		t.Fatalf("exit %d: %v", exitStatus(r.err), r.err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the adapter ran after an upgrade")
	}
}

func TestOneFailedVersionProbeBeforeDeliveryDoesNotEndAnAdapterWatch(t *testing.T) {
	t.Parallel()
	d, f := newFlakyDaemon(t)
	registerBob(t, d)
	marker := filepath.Join(t.TempDir(), "ran")
	adapter := wakeAdapter(t, `echo ran >> "`+marker+`"`)
	r, cancel := d.watching(t, "--notify-to", adapter, "--wait", "30")
	d.untilListening(t, "bob")
	f.failVersion.Store(1)
	d.mailBob(t, "alice", "first")
	runs := func() int {
		b, _ := os.ReadFile(marker)
		return len(strings.Fields(string(b)))
	}
	for i := 0; i < 400 && runs() < 1; i++ {
		time.Sleep(25 * time.Millisecond)
	}
	if runs() != 1 {
		t.Fatalf("first delivery: %d", runs())
	}
	time.Sleep(3 * time.Second)
	select {
	case <-r.done:
		t.Fatalf("the watch ended on one failed probe: %v", r.err)
	default:
	}
	d.untilListening(t, "bob")
	d.mailBob(t, "alice", "second")
	for i := 0; i < 600 && runs() < 2; i++ {
		time.Sleep(25 * time.Millisecond)
	}
	d.untilListening(t, "bob")
	cancel()
	r.finished(t)
	if runs() != 2 {
		t.Fatalf("deliveries: %d", runs())
	}
}

func TestAPersistentVersionProbeFailureLeavesTheAdapterIdleUntilTheProbeAnswers(t *testing.T) {
	t.Parallel()
	d, f := newFlakyDaemon(t)
	d.pace = shortTurns(time.Second, 20*time.Millisecond, 300*time.Millisecond)
	registerBob(t, d)
	marker := filepath.Join(t.TempDir(), "ran")
	adapter := wakeAdapter(t, `echo ran >> "`+marker+`"`)
	r, cancel := d.watching(t, "--notify-to", adapter, "--wait", "1")
	d.untilListening(t, "bob")
	f.versionDown.Store(true)
	time.Sleep(1200 * time.Millisecond)
	d.mailBob(t, "alice", "one")
	time.Sleep(800 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the adapter ran while the version could not be verified")
	}
	f.versionDown.Store(false)
	for i := 0; i < 400; i++ {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("the adapter never ran after the probe answered")
	}
	d.untilListening(t, "bob")
	cancel()
	r.finished(t)
	if r.err != nil {
		t.Fatalf("exit %d: %v", exitStatus(r.err), r.err)
	}
}

func TestInterruptingAnIdleAdapterWatchDuringVerificationStopsCleanly(t *testing.T) {
	t.Parallel()
	d, f := newFlakyDaemon(t)
	d.pace = shortTurns(time.Second, 300*time.Millisecond, time.Minute)
	registerBob(t, d)
	marker := filepath.Join(t.TempDir(), "ran")
	adapter := wakeAdapter(t, `echo ran >> "`+marker+`"`)
	r, cancel := d.watching(t, "--notify-to", adapter, "--wait", "1")
	d.untilListening(t, "bob")
	f.versionDown.Store(true)
	time.Sleep(1500 * time.Millisecond)
	cancel()
	r.finished(t)
	if r.err != nil {
		t.Fatalf("exit %d: %v", exitStatus(r.err), r.err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the adapter ran")
	}
}

func TestAnAdapterWatchStartedWhileTheDaemonIsDownSurvivesRoundsAndRunsTheAdapterOnceAfterRecovery(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	d.pace = shortTurns(time.Second, 20*time.Millisecond, 300*time.Millisecond)
	registerBob(t, d)
	marker := filepath.Join(t.TempDir(), "ran")
	adapter := wakeAdapter(t, `echo ran >> "`+marker+`"`)
	d.stopLocalAPI(t)
	r, cancel := d.watching(t, "--notify-to", adapter, "--wait", "1")
	time.Sleep(2500 * time.Millisecond)
	select {
	case <-r.done:
		t.Fatalf("the adapter watch ended during the outage: exit %d: %v", exitStatus(r.err), r.err)
	default:
	}
	d.startLocalAPI(t)
	d.untilListening(t, "bob")
	d.mailBob(t, "alice", "after the outage")
	for i := 0; i < 400; i++ {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	d.untilListening(t, "bob")
	cancel()
	r.finished(t)
	b, err := os.ReadFile(marker)
	if err != nil || strings.Count(string(b), "ran") != 1 {
		t.Fatalf("adapter runs %q %v", b, err)
	}
}
