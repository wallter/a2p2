package main

import (
	"context"
	"io"
	"os"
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

// [D109] a2p2 stop says on stderr that it stopped and that the next command
// on this machine starts it again; when no daemon was running, the only
// answer is that fact, on stdout.
func TestStopSaysTheNextCommandStartsItAgain(t *testing.T) {
	fresh := t.TempDir() // no daemon was ever here
	t.Setenv("A2P2_HOME", fresh)
	out, serr, err := stopLine(t)
	if err != nil || out != "not running\n" || serr != "" {
		t.Fatalf("no daemon: out %q, stderr %q, err %v", out, serr, err)
	}
	d := wholeDaemon(t)
	t.Setenv("A2P2_HOME", d.home)
	out, serr, err = stopLine(t)
	if err != nil || out != "" || !strings.Contains(serr, "stopped; the next a2p2 command on this machine starts it again") {
		t.Fatalf("stop: out %q, stderr %q, err %v", out, serr, err)
	}
}

// stopLine runs a2p2 stop and returns what it printed, on stdout and on
// stderr.
func stopLine(t *testing.T) (string, string, error) {
	t.Helper()
	ro, wo, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	re, we, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = wo, we
	outc, errc := make(chan string), make(chan string)
	go func() { b, _ := io.ReadAll(ro); outc <- string(b) }()
	go func() { b, _ := io.ReadAll(re); errc <- string(b) }()
	err = run(context.Background(), "stop", nil)
	wo.Close()
	we.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	return <-outc, <-errc, err
}
