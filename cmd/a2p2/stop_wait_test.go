package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A script removes the home right after `stop`, so stop returns only once
// the daemon has gone, and says so when it has not within the limit.
func TestStopWaitsForTheDaemonToExitAndSaysWhenItDidNot(t *testing.T) {
	d := newDaemonForCLI(t)
	oldWait, oldLimit := waitStopped, stopWait
	t.Cleanup(func() { waitStopped, stopWait = oldWait, oldLimit })
	stopWait = 3 * time.Second
	var gotHome string
	var gotLimit time.Duration
	waitStopped = func(home string, limit time.Duration) bool { gotHome, gotLimit = home, limit; return true }
	if err := stopDaemon(newCmd(context.Background(), "stop"), d.cl); err != nil {
		t.Fatal(err)
	}
	if gotHome == "" || gotLimit != 3*time.Second {
		t.Fatalf("stop did not wait for the daemon: home %q, limit %s", gotHome, gotLimit)
	}
	waitStopped = func(string, time.Duration) bool { return false }
	if err := stopDaemon(newCmd(context.Background(), "stop"), d.cl); err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("a daemon that did not exit in time: %v", err)
	}
}
