//go:build !windows

package main

import (
	"os"
	"path/filepath"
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
