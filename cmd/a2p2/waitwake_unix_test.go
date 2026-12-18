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
	shortTurns(t, time.Second, 20*time.Millisecond, 5*time.Second)
	d, f := newFlakyDaemon(t)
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
	cancel()
	r.finished(t)
	if runs() != 2 {
		t.Fatalf("deliveries: %d", runs())
	}
}

func TestAPersistentVersionProbeFailureLeavesTheAdapterIdleAndExitsTwo(t *testing.T) {
	shortTurns(t, time.Second, 20*time.Millisecond, time.Second)
	d, f := newFlakyDaemon(t)
	registerBob(t, d)
	marker := filepath.Join(t.TempDir(), "ran")
	adapter := wakeAdapter(t, `echo ran >> "`+marker+`"`)
	r, _ := d.watching(t, "--notify-to", adapter, "--wait", "1")
	d.untilListening(t, "bob")
	f.versionDown.Store(true)
	time.Sleep(1200 * time.Millisecond)
	d.mailBob(t, "alice", "one")
	r.finished(t)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the adapter ran")
	}
	if exitStatus(r.err) != 2 {
		t.Fatalf("exit %d: %v", exitStatus(r.err), r.err)
	}
}

func TestInterruptingAnIdleAdapterWatchDuringVerificationStopsCleanly(t *testing.T) {
	shortTurns(t, time.Second, 300*time.Millisecond, time.Minute)
	d, f := newFlakyDaemon(t)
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

func TestAnAdapterWatchVerificationEndsAtItsOneDeadline(t *testing.T) {
	shortTurns(t, time.Second, 700*time.Millisecond, time.Second)
	d, f := newFlakyDaemon(t)
	registerBob(t, d)
	r, _ := d.watching(t, "--notify-to", wakeAdapter(t, "true"), "--wait", "1")
	d.untilListening(t, "bob")
	f.versionDown.Store(true)
	start := time.Now()
	r.finished(t)
	if took := time.Since(start); exitStatus(r.err) != 2 || took > 2200*time.Millisecond {
		t.Fatalf("exit %d after %s: %v", exitStatus(r.err), took, r.err)
	}
}
