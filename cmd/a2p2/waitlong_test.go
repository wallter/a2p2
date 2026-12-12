package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func shortTurns(t *testing.T, turn, retry, retryFor time.Duration) {
	a, b, c := inboxTurn, waitRetry, waitRetryFor
	inboxTurn, waitRetry, waitRetryFor = turn, retry, retryFor
	t.Cleanup(func() { inboxTurn, waitRetry, waitRetryFor = a, b, c })
}

// sendsSoon sends a message to bob after d.
func sendsSoon(t *testing.T, d *daemonForCLI, after time.Duration) {
	ctx := context.Background()
	alice, err := d.s.Register(ctx, "test", "alice", "/w/alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.Register(ctx, "test", "bob", "/w/bob"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		time.Sleep(after)
		_, err := d.s.Send(ctx, node.SendInput{Agent: alice.ID, Room: "local", Text: "wake up"})
		done <- err
	}()
	t.Cleanup(func() {
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

// A wait longer than one call to the daemon ends when a message arrives,
// not at the end of a call, and --peek leaves it unread.
//
// Requirements: A1
func TestInboxWaitsOverManyCallsAndEndsWhenAMessageArrives(t *testing.T) {
	shortTurns(t, 100*time.Millisecond, 10*time.Millisecond, time.Second)
	var calls atomic.Int32
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/inbox") {
				calls.Add(1)
			}
			h.ServeHTTP(w, r)
		})
	})
	sendsSoon(t, d, 500*time.Millisecond)
	start := time.Now()
	for range 2 { // the second finds it still unread
		out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--wait", "3600")
		if err != nil || !strings.Contains(out, "wake up") {
			t.Fatalf("%q %v", out, err)
		}
	}
	if n := calls.Load(); n < 4 || time.Since(start) > 30*time.Second {
		t.Fatalf("%d calls in %s", n, time.Since(start))
	}
	if out, _, err := d.run(t, false, "", "inbox", "--as", "carol", "--wait", "0"); err != nil || !strings.Contains(out, "no unread") {
		t.Fatalf("without a wait: %q %v", out, err)
	}
}

// A daemon that is away for a moment, as in an upgrade, does not end a long
// wait; one that stays away does, with its error.
//
// Requirements: A1
func TestALongWaitOutlivesARestartOfTheDaemonButNotItsEnd(t *testing.T) {
	shortTurns(t, 100*time.Millisecond, 20*time.Millisecond, 500*time.Millisecond)
	var away atomic.Int32
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/inbox") && away.Add(-1) >= 0 {
				panic(http.ErrAbortHandler) // the connection ends without an answer
			}
			h.ServeHTTP(w, r)
		})
	})
	sendsSoon(t, d, 300*time.Millisecond)
	away.Store(3)
	if out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--wait", "3600"); err != nil || !strings.Contains(out, "wake up") {
		t.Fatalf("after a restart: %q %v", out, err)
	}
	away.Store(1 << 30)
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--wait", "3600"); err == nil || !strings.Contains(err.Error(), "has not answered for") {
		t.Fatalf("a daemon that stays away: %v", err)
	}
}

// status tells a machine that only dials out from one that fails: the
// sentence existed and status did not use it.
//
// Requirements: N1
func TestStatusShowsAMachineThatOnlyDialsOutAsWorking(t *testing.T) {
	far := strings.Repeat("ab", 32)
	in := []node.ConnectIn{{Node: far, AgoS: 45}}
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/status") {
				h.ServeHTTP(w, r)
				return
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			var st localapi.Status
			if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
				t.Error(err)
			}
			st.Peers = []localapi.Peer{{Node: far, Name: "far", Transport: &localapi.Transport{
				Transport: "pinned", Failure: "pinned: peer: no usable address", FailedAt: "2026-12-12T10:00:00Z"}}}
			st.Reach.ConnectedIn = in
			b, _ := json.Marshal(st)
			for k, v := range rec.Header() {
				w.Header()[k] = v
			}
			w.Header().Del("Content-Length")
			w.Write(b)
		})
	})
	out, _, err := d.run(t, false, "", "status")
	if err != nil || !strings.Contains(out, "outbound-only: it dials us (last 45 s ago)") || strings.Contains(out, "failing since") {
		t.Fatalf("%v\n%s", err, out)
	}
	in = nil
	if out, _, err = d.run(t, false, "", "status"); err != nil || !strings.Contains(out, "failing since") {
		t.Fatalf("never connected in: %v\n%s", err, out)
	}
}
