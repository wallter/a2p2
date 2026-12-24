package node

import (
	"testing"
	"time"
)

// Whoever looks sees the agent's own wait, not a watcher that has run for longer.
func TestAWatcherIsNamedOnlyIfNoOtherListenerIsOpen(t *testing.T) {
	t.Parallel()
	b := NewAgentBoard()
	now := time.Now()
	begin := func(kind string, ago time.Duration) func(string) error {
		_, end, err := b.begin(t.Context(), "w", ListenOpts{Kind: kind, Since: now.Add(-ago)}, waitScope{})
		if err != nil {
			t.Fatal(err)
		}
		return end
	}
	begin(ListenWatch, 3*time.Hour)
	if l := b.listener("w"); l.Kind != ListenWatch || l.Others != 0 {
		t.Fatalf("a watcher alone: %+v", l)
	}
	end := begin(ListenWait, time.Hour)
	begin(ListenInbox, time.Minute)
	if l := b.listener("w"); l.Kind != ListenWait || l.Others != 2 {
		t.Fatalf("the oldest of the others: %+v", l)
	}
	end(EndedMail)
	if l := b.listener("w"); l.Kind != ListenInbox || l.Others != 1 {
		t.Fatalf("after the wait: %+v", l)
	}
}

// A wait that was replaced must not hand out its mail, also if it had found it.
func TestAReplacedWaitDoesNotReturnTheMailItFound(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	e.send(SendInput{Agent: alice, Text: "one", To: []string{bob}})
	since := time.Now().Add(-time.Hour)
	wait := func(n time.Duration) WaitView {
		return e.wait(bob, WaitOpts{Signal: true, InboxOpts: InboxOpts{Listen: ListenOpts{Kind: ListenWait, Since: since.Add(n)}}})
	}
	var newer WaitView
	hook(t, e.s.m, "wait:found", func() error {
		e.s.m.testHook = nil
		newer = wait(time.Minute)
		return nil
	})
	if older := wait(0); !older.Replaced || older.Unread != 0 || len(older.Signal) != 0 {
		t.Fatalf("the older wait: %+v", older)
	}
	if newer.Replaced || len(newer.Signal) != 1 {
		t.Fatalf("the newer wait: %+v", newer)
	}
}
