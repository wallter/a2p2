package node

import (
	"context"
	"testing"
	"time"
)

// F4: Earlier is set only for an empty inbox of a label registered within
// NewLabelWindow, and counts what the room held before.
func TestInboxTellsANewLabelHowManyEarlierMessagesTheRoomHolds(t *testing.T) {
	e := newSurf(t)
	now := time.Now()
	e.now = func() time.Time { return now }
	e.restart()
	alice := e.agent("alice")
	e.send(SendInput{Agent: alice, Text: "one"})
	e.send(SendInput{Agent: alice, Text: "two"})
	bob := e.agent("bob")
	look := func(agent string) InboxView {
		v, err := e.s.Inbox(context.Background(), agent, "", InboxOpts{})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := look(bob); len(v.Entries) != 0 || v.Earlier != 2 {
		t.Fatalf("bob, new: %+v", v)
	}
	now = now.Add(NewLabelWindow + time.Minute)
	if v := look(bob); v.Earlier != 0 {
		t.Fatalf("bob after the window: %+v", v)
	}
	// Setting a level reads too, but says nothing about earlier mail.
	carol := e.agent("carol")
	v, err := e.s.Inbox(context.Background(), carol, "", InboxOpts{Level: "addressed"})
	if err != nil || v.Earlier != 0 {
		t.Fatalf("carol with a level: %+v %v", v, err)
	}
}

func TestANewLabelThatConfirmedItsMessagesGetsNoNewHereHint(t *testing.T) {
	e := newSurf(t)
	now := time.Now()
	e.now = func() time.Time { return now }
	e.restart()
	alice := e.agent("alice")
	e.send(SendInput{Agent: alice, Text: "before"})
	bob := e.agent("bob")
	now = now.Add(time.Second)
	e.send(SendInput{Agent: alice, Text: "one", To: []string{bob}})
	e.send(SendInput{Agent: alice, Text: "two", To: []string{bob}})
	if es := e.read(bob); len(es) != 2 {
		t.Fatalf("bob read %d", len(es))
	}
	v, err := e.s.Inbox(context.Background(), bob, "", InboxOpts{})
	if err != nil || len(v.Entries) != 0 || v.Earlier != 0 {
		t.Fatalf("bob after confirming: %+v %v", v, err)
	}
}

func TestNewHereNoteSaysHowManyAndWhere(t *testing.T) {
	for _, tc := range []struct {
		n    int
		want string
	}{
		{1, "bob is new here; 1 earlier message is in a2p2 history."},
		{7, "bob is new here; 7 earlier messages are in a2p2 history."},
		{MaxEarlier, "bob is new here; 50 or more earlier messages are in a2p2 history."},
	} {
		if got := NewHereNote("bob", tc.n, "a2p2 history"); got != tc.want {
			t.Errorf("%d: %q", tc.n, got)
		}
	}
}
