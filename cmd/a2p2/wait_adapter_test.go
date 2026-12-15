//go:build !windows

package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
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
		{"--watch"}, {"--watch", "--notify"}, {"--watch", "--json"},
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

func TestWatchCanceledBeforeAdapterStartsExitsCleanly(t *testing.T) {
	path := wakeAdapter(t, "exit 2")
	ctx, cancel := context.WithCancel(t.Context())
	var d wakeDelivery
	err := d.watchMail(ctx, func() error {
		cancel()
		return deliverWake(ctx, path, time.Second)
	})
	if err != nil {
		t.Fatalf("canceled before launch: %v", err)
	}
}

func TestWakeAdapterDeadline(t *testing.T) {
	path := wakeAdapter(t, "exec sleep 20")
	if err := deliverWake(t.Context(), path, 100*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) || exitCode(err) != 2 {
		t.Fatalf("want deadline error with exit 2, got %v", err)
	}
}

// A successful adapter has already queued the prompt. Retry the same
// commit on a dropped or stalled connection, never the adapter. If both attempts
// fail the watcher must stop instead of immediately waking again.
func TestWaitStopsWatcherWhenAcceptedWakeCannotBeRecorded(t *testing.T) {
	for _, tc := range []struct {
		name             string
		drops, exit      int
		lostReply, stall bool
	}{
		{"one lost commit", 1, 0, false, false},
		{"one lost reply", 1, 0, true, false},
		{"both commits lost", 2, 2, false, false},
		{"stalled commit", 1, 0, false, true},
		{"stalled reply", 1, 0, true, true},
		{"both commits stalled", 2, 2, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var commits atomic.Int32
			d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if strings.HasSuffix(r.URL.Path, "/inbox_mark_commit") && int(commits.Add(1)) <= tc.drops {
						if tc.lostReply {
							h.ServeHTTP(httptest.NewRecorder(), r)
						}
						if tc.stall {
							// A fully read request lets net/http notice the client's
							// disconnect even while the handler holds the reply.
							if !tc.lostReply {
								_, _ = io.Copy(io.Discard, r.Body)
							}
							select {
							case <-r.Context().Done():
							case <-time.After(4 * time.Second):
								// Bound the test handler even if the transport misses cancellation.
							}
						}
						panic(http.ErrAbortHandler)
					}
					h.ServeHTTP(w, r)
				})
			})
			registerBob(t, d)
			d.mailBob(t, "alice", "private body")
			path := wakeAdapter(t, `echo queued >> "$0.log"`)
			out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--notify-to", path, "--wait", "5")
			if exitCode(err) != tc.exit || out != "" || commits.Load() != 2 {
				t.Fatalf("exit %d want %d, output %q, commits %d: %v", exitCode(err), tc.exit, out, commits.Load(), err)
			}
			if err != nil && (!strings.Contains(err.Error(), "accepted") || strings.Contains(err.Error(), "private body")) {
				t.Fatalf("ambiguous delivery diagnostic: %v", err)
			}
			if log, err := os.ReadFile(path + ".log"); err != nil || string(log) != "queued\n" {
				t.Fatalf("adapter log %q: %v", log, err)
			}
			out, _, err = d.run(t, false, "", "wait", "--as", "bob", "--wait", "1")
			if tc.exit == 0 && exitCode(err) != 3 || tc.exit == 2 && (err != nil || !strings.Contains(out, "private body")) {
				t.Fatalf("next wait after %s: %q %v", tc.name, out, err)
			}
		})
	}
}

func TestWaitDoesNotWakeWithoutAReportToken(t *testing.T) {
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/inbox_mark") {
				w.Write([]byte(`{"unread":1,"newest":{"text":"no mark"}}`))
				return
			}
			h.ServeHTTP(w, r)
		})
	})
	registerBob(t, d)
	path := wakeAdapter(t, `echo queued >> "$0.log"`)
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--notify-to", path, "--wait", "5")
	if exitCode(err) != 2 || out != "" {
		t.Fatalf("missing mark: %q %v", out, err)
	}
	if _, err := os.Stat(path + ".log"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected adapter log: %v", err)
	}
}

// A daemon that restarted between the look and the commit no longer
// knows the token. Exercise the real commit handler with an unknown mark.
func TestWaitStopsAfterDaemonForgetsAcceptedWake(t *testing.T) {
	for _, tc := range []struct {
		name  string
		drops int32
	}{
		{"immediate", 0},
		{"after connection loss", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var commits atomic.Int32
			d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if strings.HasSuffix(r.URL.Path, "/inbox_mark") {
						w.Write([]byte(`{"unread":1,"newest":{"text":"private body"},"mark":"forgotten"}`))
						return
					}
					if strings.HasSuffix(r.URL.Path, "/inbox_mark_commit") {
						if commits.Add(1) <= tc.drops {
							panic(http.ErrAbortHandler)
						}
					}
					h.ServeHTTP(w, r)
				})
			})
			registerBob(t, d)
			path := wakeAdapter(t, `echo queued >> "$0.log"`)
			out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--watch", "--notify-to", path, "--wait", "5")
			if exitCode(err) != 2 || out != "" || commits.Load() != tc.drops+1 || !strings.Contains(err.Error(), "accepted") {
				t.Fatalf("forgotten mark: output %q, commits %d: %v", out, commits.Load(), err)
			}
			if log, err := os.ReadFile(path + ".log"); err != nil || string(log) != "queued\n" {
				t.Fatalf("adapter log %q: %v", log, err)
			}
		})
	}
}

func TestWatcherRemembersOnlyConfirmedBatches(t *testing.T) {
	d := newDaemonForCLI(t)
	ctx := t.Context()
	bob, err := d.s.Register(ctx, "test", "bob", "/w/bob")
	if err != nil {
		t.Fatal(err)
	}
	d.mailBob(t, "alice", "one")
	q := localapi.InboxReq{Agent: bob.ID, WaitMark: true, SignalOnly: true}
	_, p, err := inboxPage(ctx, d.cl, q, 0, time.Now().Add(time.Second))
	if err != nil || p.Batch == "" {
		t.Fatalf("batch %q: %v", p.Batch, err)
	}
	w := wakeDelivery{path: wakeAdapter(t, `
if [ ! -f "$0.ready" ]; then
 touch "$0.ready"
 exit 3
fi
echo accepted >> "$0.log"`)}
	if err := w.accept(ctx, d.cl, bob.ID, p); err == nil || w.batch != "" {
		t.Fatal("remembered a failed handoff")
	}
	// Commit is idempotent. The second pass must skip the adapter.
	for range 2 {
		if err := w.accept(ctx, d.cl, bob.ID, p); err != nil {
			t.Fatal(err)
		}
	}
	bad := p
	bad.Mark = "forgotten"
	if err := w.accept(ctx, d.cl, bob.ID, bad); exitCode(err) != 2 || !strings.Contains(err.Error(), "duplicate wake skipped") {
		t.Fatalf("missing commit on replay: %v", err)
	}
	p.Batch = "" // Legacy daemon. Each positive report requires handoff.
	for range 2 {
		if err := w.accept(ctx, d.cl, bob.ID, p); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := os.ReadFile(w.path + ".log"); err != nil || string(got) != strings.Repeat("accepted\n", 3) {
		t.Fatalf("deliveries %q: %v", got, err)
	}
	d.mailBob(t, "alice", "two")
	_, next, err := inboxPage(ctx, d.cl, q, 0, time.Now().Add(time.Second))
	if err != nil || !next.Overlap || next.Unread != 1 {
		t.Fatalf("next signal: %+v %v", next, err)
	}
	if err := w.accept(ctx, d.cl, bob.ID, next); err != nil || !w.overlap {
		t.Fatalf("ongoing burst: %v", err)
	}
	if err := w.accept(ctx, d.cl, bob.ID, next); err != nil || w.overlap {
		t.Fatalf("replay treated as ongoing burst: %v", err)
	}
}

// Requirements: A1
func TestWatchStopsWhenAdapterDiesAfterQueuing(t *testing.T) {
	checkUncertainWake(t, `kill -TERM "$$"`, "--watch")
}

// Requirements: A1
func TestWatchStopsWhenAdapterReportsUncertainDelivery(t *testing.T) {
	t.Run("watch", func(t *testing.T) { checkUncertainWake(t, "exit 2", "--watch") })
	t.Run("once", func(t *testing.T) { checkUncertainWake(t, "exit 2") })
}

func checkUncertainWake(t *testing.T, finish string, flags ...string) {
	t.Helper()
	d := newDaemonForCLI(t)
	registerBob(t, d)
	d.mailBob(t, "alice", "private body")
	// Stop a broken watcher on the second attempt. The log must
	// contain just the first handoff.
	path := wakeAdapter(t, `
if [ -f "$0.log" ]; then
  echo again >> "$0.log"
  kill -TERM "$$"
fi
echo queued >> "$0.log"
`+finish)
	args := []string{"--as", "bob", "--notify-to", path, "--wait", "5"}
	out, _, err := d.run(t, false, "", "wait", append(args, flags...)...)
	if exitCode(err) != 2 || out != "" || !strings.Contains(err.Error(), "already") || strings.Contains(err.Error(), "private body") {
		t.Fatalf("ambiguous adapter result: %q, %v", out, err)
	}
	if log, err := os.ReadFile(path + ".log"); err != nil || string(log) != "queued\n" {
		t.Fatalf("adapter log %q: %v", log, err)
	}
	out, _, err = d.run(t, false, "", "wait", "--as", "bob", "--wait", "1")
	if err != nil || !strings.Contains(out, "private body") {
		t.Fatalf("unconfirmed handoff suppressed mail: %q, %v", out, err)
	}
}
