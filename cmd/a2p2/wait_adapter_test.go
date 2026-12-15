//go:build !windows

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/harness"
)

func wakeAdapter(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "adapter with spaces")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+body+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

// D120. The first process fails. A new wait must still see the original
// mail, and a successful retry must silence further reports of it.
func TestWaitCommitsOnlyAfterAdapterAccepts(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	d.mailBob(t, "alice", "untrusted message")
	path := wakeAdapter(t, `
[ "$#" = 1 ] || exit 8
echo 'adapter stdout'
printf '%s\n' "$1" >> "$0.log"
if [ ! -f "$0.ready" ]; then
  touch "$0.ready"
  exit 3
fi`)
	args := []string{"--as", "bob", "--room", "local", "--notify-to", path, "--wait", "1"}
	for i, want := range []int{1, 0, 3} {
		out, _, err := d.run(t, false, "", "wait", args...)
		if exitCode(err) != want || out != "" {
			t.Fatalf("attempt %d: want exit %d, got %d %q %v", i, want, exitCode(err), out, err)
		}
	}
	got, err := os.ReadFile(path + ".log")
	if err != nil || string(got) != strings.Repeat(harness.WakePrompt+"\n", 2) {
		t.Fatalf("adapter input %q: %v", got, err)
	}
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek")
	if err != nil || !strings.Contains(out, "untrusted message") {
		t.Fatalf("mail no longer unread: %q %v", out, err)
	}
}

func TestWaitRejectsAmbiguousAdaptersBeforeWaiting(t *testing.T) {
	d := newDaemonForCLI(t)
	path := wakeAdapter(t, "exit 0")
	for _, args := range [][]string{
		{"--notify-to= "}, {"--notify-to="}, {"--notify-to", "sh"},
		{"--notify-to", path + ".absent"}, {"--notify-to", filepath.Dir(path)},
		{"--notify-to", path, "--json"}, {"--notify-to", path, "--notify"},
		{"--notify-to", path, "--notify-to", path},
	} {
		if _, _, err := d.run(t, false, "", "wait", append([]string{"--as", "bob", "--wait", "1"}, args...)...); exitCode(err) != 2 {
			t.Fatalf("%q: want usage error, got %v", args, err)
		}
	}
}

func TestWakeAdapterDeadline(t *testing.T) {
	path := wakeAdapter(t, "exec sleep 20")
	if err := deliverWake(t.Context(), path, 100*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want deadline error, got %v", err)
	}
}
