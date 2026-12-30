package main

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/mailwait"
)

func TestFollowPrintsAndReportsEachBatchOnce(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	bob, err := d.s.Register(t.Context(), "test", "bob", "/w/bob")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	d.ctx = ctx
	r := d.runBackground(t, "wait", "--as", "bob", "--settle", "0", "--follow")
	for _, body := range []string{"first batch", "second batch"} {
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", body)
		// The pipe can show the text before the next poll confirms it.
		deadline := time.Now().Add(10 * time.Second)
		for {
			v, err := d.s.Unread(t.Context(), bob.ID, "", false)
			if err != nil {
				t.Fatal(err)
			}
			if v.Count == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%q still unread", body)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	cancel()
	r.finished(t)
	if exitCode(r.err) != 3 || strings.Count(r.out, "first batch") != 1 || strings.Count(r.out, "second batch") != 1 {
		t.Fatalf("%q %v", r.out, r.err)
	}
}

func TestFollowWhoseOutputFailsLeavesMailUnread(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	registerBob(t, d)
	d.mailBob(t, "alice", "one")
	d.brokenOut = true
	if _, _, err := d.run(t, false, "", "wait", "--as", "bob", "--settle", "0", "--follow"); exitCode(err) != 1 {
		t.Fatal(err)
	}
	d.brokenOut = false
	if out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek"); err != nil || !strings.Contains(out, "one") {
		t.Fatalf("mail after failed output: %q %v", out, err)
	}
}

func TestFollowDrainsPagesOnceAndLeavesACutMessageUnread(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	mailBobMany(t, d, 16, func(i int) string {
		if i == 0 {
			return tag(i) + strings.Repeat("\n", 7800) + "tail"
		}
		return tag(i) + strings.Repeat("x", 2000)
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	d.ctx = ctx
	r := d.runBackground(t, "wait", "--as", "bob", "--settle", "0", "--follow")
	for unreadOfBob(t, d) != 1 {
		if ctx.Err() != nil {
			t.Fatal("follow did not drain complete messages")
		}
		time.Sleep(5 * time.Millisecond)
	}
	d.untilListening(t, "bob")
	next := d.runBackground(t, "wait", "--as", "bob", "--settle", "0")
	r.finished(t)
	if r.err != nil || !strings.Contains(r.out, "took over") || !strings.Contains(r.out, "cut ones stay unread") {
		t.Fatalf("expected takeover after a cut page: %v, last lines %q", r.err, r.out[max(0, len(r.out)-250):])
	}
	for i := 0; i < 16; i++ {
		if n := strings.Count(r.out, tag(i)); n != 1 {
			t.Fatalf("message %d appeared %d times", i, n)
		}
	}
	d.mailBob(t, "alice", "new mail")
	next.finished(t)
	if next.err != nil || !strings.Contains(next.out, "new mail") {
		t.Fatalf("new wait: %v, %q", next.err, next.out)
	}
}

func TestFollowRetriesReceiptAfterRestartWithoutReprinting(t *testing.T) {
	t.Parallel()
	var reports atomic.Int32
	d := newDaemonForCLIWith(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/reported") && reports.Add(1) <= 2 {
				localapi.StartingOrStopping(w)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	d.pace = mailwait.Pace{Retry: time.Millisecond}
	registerBob(t, d)
	d.mailBob(t, "alice", "printed once")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	d.ctx = ctx
	r := d.runBackground(t, "wait", "--as", "bob", "--settle", "0", "--follow")
	for reports.Load() < 3 && ctx.Err() == nil {
		time.Sleep(5 * time.Millisecond)
	}
	d.untilListening(t, "bob")
	cancel()
	r.finished(t)
	if reports.Load() != 3 || strings.Count(r.out, "printed once") != 1 {
		t.Fatalf("%d reports, %q %v", reports.Load(), r.out, r.err)
	}
}
