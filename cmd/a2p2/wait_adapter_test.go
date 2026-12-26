//go:build !windows

package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/mailwait"
)

func wakeAdapter(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "adapter with spaces")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\necho $$ > \"$0.pid\"\n"+body+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

// startWatch runs a2p2 wait --watch for bob with the adapter and returns how to
// stop it. started reads the adapter's log once it has n lines.
func startWatch(t *testing.T, d *daemonForCLI, path string) (stop func() *waitRun, started func(n int) string) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	d.ctx = ctx
	d.pace = mailwait.Pace{Retry: 5 * time.Millisecond, RetryCap: 20 * time.Millisecond}
	r := d.runBackground(t, "wait", "--as", "bob", "--room", "local", "--settle", "0", "--watch", "--notify-to", path)
	started = func(n int) string {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			b, _ := os.ReadFile(path + ".log")
			if strings.Count(string(b), "\n") >= n {
				return string(b)
			}
			if time.Now().After(end) {
				t.Fatalf("the adapter ran %d times, want %d", strings.Count(string(b), "\n"), n)
			}
		}
	}
	return func() *waitRun {
		t.Helper()
		// The log is written before the adapter ends, and an adapter that is stopped is uncertain.
		b, _ := os.ReadFile(path + ".pid")
		for pid, _ := strconv.Atoi(strings.TrimSpace(string(b))); pid > 0 && syscall.Kill(pid, 0) == nil; {
			time.Sleep(time.Millisecond)
		}
		cancel()
		r.finished(t)
		d.ctx = nil
		return r
	}, started
}

func TestAWatchRunsItsAdapterOnceForEachBatchOfNewMail(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	registerBob(t, d)
	path := wakeAdapter(t, `
[ "$#" = 1 ] || exit 8
echo 'adapter stdout'
printf '%s\n' "$1" >> "$0.log"`)
	d.mailBob(t, "alice", "untrusted message")
	stop, started := startWatch(t, d, path)
	started(1)

	// A daemon that restarts forgets what it signalled; the watch does not.
	d.untilListening(t, "bob")
	d.stopLocalAPI(t)
	for d.s.Listening("bob") {
		time.Sleep(time.Millisecond)
	}
	d.freshSurface(t)
	d.startLocalAPI(t)
	d.untilListening(t, "bob")
	time.Sleep(100 * time.Millisecond)
	if got := started(1); got != harness.WakePrompt+"\n" {
		t.Fatalf("after a restart: %q", got)
	}

	d.mailBob(t, "alice", "another")
	if got := started(2); got != strings.Repeat(harness.WakePrompt+"\n", 2) {
		t.Fatalf("%q", got)
	}
	d.untilListening(t, "bob")
	if r := stop(); r.err != nil || r.out != "" {
		t.Fatalf("a stopped watch: %q %v", r.out, r.err)
	}
	if out, _, err := d.run(t, false, "", "inbox", "--as", "bob"); err != nil || !strings.Contains(out, "untrusted message") || !strings.Contains(out, "another") {
		t.Fatalf("a signal marked mail read: %q %v", out, err)
	}
}

func TestAWatchTriesAgainWhenTheAdapterDeclinesAndStopsWhenItIsUncertain(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	registerBob(t, d)
	d.mailBob(t, "alice", "one")
	path := wakeAdapter(t, `
echo ran >> "$0.log"
[ "$(wc -l < "$0.log")" -lt 2 ] && exit 1
exit 2`)
	r := d.runBackground(t, "wait", "--as", "bob", "--settle", "0", "--watch", "--notify-to", path)
	r.finished(t)
	if exitStatus(r.err) != 2 || !strings.Contains(r.err.Error(), "may already be queued") || !strings.Contains(r.serr, "Retrying in five seconds") {
		t.Fatalf("exit %d, %v, %q", exitStatus(r.err), r.err, r.serr)
	}
	if m, err := d.waitJSON(t, "--wait", "1"); err != nil || len(m.Signal) != 1 {
		t.Fatalf("mail of an uncertain signal must come again: %+v %v", m, err)
	}
}

func TestAWatchRefusesAnAdapterItCannotRun(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	path := wakeAdapter(t, "exit 0")
	for _, args := range [][]string{
		{"--notify-to= "}, {"--notify-to="}, {"--notify-to", "sh"}, {"--notify-to", path + ".absent"}, {"--notify-to", filepath.Dir(path)},
		{"--notify-to", path, "--json"}, {"--notify-to", path, "--wait", "5"}, {"--notify-to", path, "--notify-to", path},
	} {
		if _, _, err := d.run(t, false, "", "wait", append([]string{"--as", "bob", "--watch"}, args...)...); exitCode(err) != 2 {
			t.Fatalf("%q: want usage error, got %v", args, err)
		}
	}
}

func TestWakeAdapterDeadline(t *testing.T) {
	t.Parallel()
	path := wakeAdapter(t, "exec sleep 20")
	if err := runWake(t.Context(), 100*time.Millisecond, io.Discard, path, harness.WakePrompt); !errors.Is(err, context.DeadlineExceeded) || exitCode(err) != 2 {
		t.Fatalf("want deadline error with exit 2, got %v", err)
	}
}
