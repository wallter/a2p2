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
	// Cross a fallback tick. A quiet room needs no new SQL walk.
	time.Sleep(1100 * time.Millisecond)
	if n := looks.Load(); n != 1 {
		t.Fatalf("idle inbox walked %d times, want once", n)
	}
	// An unannounced write must still trigger the fallback. Touching
	// just the agent exercises the store counter without any room wake.
	if _, err := e.st.TouchAgent(context.Background(), store.Agent{ID: bob, Label: "bob"}, time.Now()); err != nil {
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
	v, err := e.s.inbox(context.Background(), "alice", "", "")
	if err != nil || len(v.Entries) != 0 {
		t.Fatalf("empty walk: %v, %v", v.Entries, err)
	}
	until := now.Add(store.Retention)
	v.expiry.merge(inboxExpiry{next: until.Add(time.Hour)})
	if !v.expiry.stable(until.Add(-time.Nanosecond)) || v.expiry.stable(until) {
		t.Fatalf("expiry %+v, want %v", v.expiry, until)
	}
	now = until
	v, err = e.s.inbox(context.Background(), "alice", "", "")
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
