package node

import (
	"context"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

func TestAnIdleInboxKeepsItsLookUntilAWrite(t *testing.T) {
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	e.send(SendInput{Agent: alice, Text: "already read"})
	e.read(bob)
	looks := e.looks()
	a := e.arm(bob, "")
	// Cross a fallback tick after a peer observation. This advances the
	// general store version but cannot change an empty inbox.
	room := e.s.LocalRoom()
	if _, err := e.st.Exchange(context.Background(), room, 0, func(tx *store.Tx) error {
		return tx.ObserveLog(room, "peer", time.Now(), store.PeerLog{})
	}); err != nil {
		t.Fatal(err)
	}
	// A returning harness and a CLI refresh only change agent metadata.
	e.agent("bob")
	if _, err := e.s.Register(t.Context(), CLIHarness, "alice", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond)
	if n := looks.Load(); n != 1 {
		t.Fatalf("idle inbox walked %d times, want once", n)
	}
	// A change without a room wake must still be caught on the next tick.
	if err := e.st.SetLevel(t.Context(), "bob", room, func(*store.Reader) (store.LevelPlan, error) {
		return store.LevelPlan{Level: store.LevelAddressed}, nil
	}); err != nil {
		t.Fatal(err)
	}
	e.waiterAfter(bob, a.x)
	if n := looks.Load(); n != 2 {
		t.Fatalf("after write: %d walks, want two", n)
	}
	m := e.send(SendInput{Agent: alice, Text: "ready", To: []string{bob}})
	onlyEntry(t, a.result(t), m.ID)
}

func TestEmptyWalkExpiresAtTheFirstClockBoundary(t *testing.T) {
	e := newSurf(t)
	now := time.Now().UTC().Truncate(time.Second)
	e.s.m.now = func() time.Time { return now }
	alice := e.agent("alice")
	e.send(SendInput{Agent: alice, Text: "own message"})
	v, err := e.s.inbox(context.Background(), "alice", "", "", nil)
	if err != nil || len(v.Entries) != 0 {
		t.Fatalf("empty walk: %v, %v", v.Entries, err)
	}
	until := now.Add(store.Retention)
	v.expiry.merge(inboxExpiry{next: until.Add(time.Hour)})
	if !v.expiry.stable(until.Add(-time.Nanosecond)) || v.expiry.stable(until) {
		t.Fatalf("expiry %+v, want %v", v.expiry, until)
	}
	now = until
	v, err = e.s.inbox(context.Background(), "alice", "", "", nil)
	if err != nil || v.expiry.stable(now.Add(-time.Hour)) {
		t.Fatalf("clock-only expiry lost on rollback: %+v, %v", v.expiry, err)
	}
}

func TestAlertSubscriptionWakesOnAnyRoom(t *testing.T) {
	var w roomWakes
	for _, room := range []string{"first", "second", roomSet} {
		c := w.wait(everyRoom)
		other := w.wait("unrelated")
		w.touch(room)
		select {
		case <-c:
		default:
			t.Fatalf("missed %q", room)
		}
		select {
		case <-other:
			t.Fatalf("woke unrelated room for %q", room)
		default:
		}
	}
}

func TestReportedAndFilteredMailDoesNotPollTheBacklog(t *testing.T) {
	e := newSurf(t)
	alice, bob, carol := e.agent("alice"), e.agent("bob"), e.agent("carol")
	old := e.send(SendInput{Agent: alice, Text: "old"})
	if v := e.lookCommit(bob, InboxOpts{Mark: true}); v.Unread != 1 {
		t.Fatal("expected one message before rearming")
	}
	looks := e.looks()
	marked, _ := e.armOpts(bob, InboxOpts{Mark: true})
	filtered, _ := e.armOpts(carol, InboxOpts{First: []string{"ready"}})
	time.Sleep(1100 * time.Millisecond)
	if n := looks.Load(); n != 2 {
		t.Fatalf("got %d walks for two idle waits, want two", n)
	}

	// Eviction has no database write or wake. The next tick must
	// report the still-unread message again.
	e.s.reported.mu.Lock()
	e.s.reported.dropOldest(true, false, "")
	e.s.reported.mu.Unlock()
	select {
	case r := <-marked.ch:
		if r.err != nil || r.v.Unread != 1 || r.v.Newest == nil || r.v.Newest.ID != old.ID {
			t.Fatalf("after eviction: %+v, %v", r.v.Newest, r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("mark eviction was missed")
	}
	next := e.send(SendInput{Agent: alice, Text: "ready now"})
	onlyEntry(t, filtered.result(t), next.ID)
}
