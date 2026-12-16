package node

import (
	"context"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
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

// F4, D109: an unscoped empty inbox of a new label says where the earlier
// messages are: the rooms holding them, most first, at most
// maxEarlierRooms, each with its label as shown. A read scoped to a room
// names none, its caller knowing the room.
func TestEarlierRoomsNameWhereTheEarlierMessagesAre(t *testing.T) {
	e := newSurf(t)
	ctx := context.Background()
	now := time.Now().Truncate(time.Millisecond)
	e.now = func() time.Time { return now }
	e.restart()
	alice := e.agent("alice")
	rooms := map[string]string{}
	for i, label := range []string{"team", "ops", "ops"} {
		r, err := e.s.CreateRoom(ctx, label)
		if err != nil {
			t.Fatal(err)
		}
		rooms[[]string{"team", "third", "fourth"}[i]] = r.ID
	}
	for range 3 { // local
		e.send(SendInput{Agent: alice, Text: "local"})
	}
	for range 4 {
		e.send(SendInput{Agent: alice, Text: "team", Room: rooms["team"]})
	}
	for range 2 {
		e.send(SendInput{Agent: alice, Text: "third", Room: rooms["third"]})
	}
	for range 1 {
		e.send(SendInput{Agent: alice, Text: "fourth", Room: rooms["fourth"]})
	}
	now = now.Add(time.Minute)
	bob := e.agent("bob")
	v, err := e.s.Inbox(ctx, bob, "", InboxOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if v.Earlier != 10 {
		t.Fatalf("Earlier = %d, want 10", v.Earlier)
	}
	// Most first, the fourth room left out at maxEarlierRooms. Two rooms
	// share the label ops, so each is shown as ops#<tag> and named by its
	// id, as is any label that is not one plain word (review 10).
	want := []EarlierRoom{{Label: "team", Select: "team", Count: 4}, {Label: "local", Select: "local", Count: 3},
		{Label: "ops#" + rooms["third"][2:10], Select: rooms["third"], Count: 2}}
	if len(v.EarlierRooms) != len(want) {
		t.Fatalf("EarlierRooms = %+v, want %+v", v.EarlierRooms, want)
	}
	for i := range want {
		if v.EarlierRooms[i] != want[i] {
			t.Fatalf("EarlierRooms = %+v, want %+v", v.EarlierRooms, want)
		}
	}
	// A read scoped to a room names no room.
	v, err = e.s.Inbox(ctx, bob, rooms["team"], InboxOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if v.Earlier != 4 || len(v.EarlierRooms) != 0 {
		t.Fatalf("scoped read: %+v %v", v, err)
	}
}

func TestEarlierCountResumesAtEditsAndHonorsExpiry(t *testing.T) {
	e := newSurf(t)
	now := time.Now().Truncate(time.Millisecond)
	e.now = func() time.Time { return now }
	e.restart()
	agent := e.agent("writer")
	send := func(text string) Sent { return e.send(SendInput{Agent: agent, Text: text}) }
	first := now
	room := e.s.LocalRoom()
	check := func(want int, walk bool) {
		t.Helper()
		kept := 0
		keepHook = func() { kept++ }
		defer func() { keepHook = nil }()
		got := e.s.earlierIn(t.Context(), room, first)
		if got != want || (kept > 0) != walk {
			t.Fatalf("earlier = %d, decoded %d records, want %d and history walk %v", got, kept, want, walk)
		}
	}
	send("oldest")
	edited := send("draft")
	newest := send("newest")
	check(3, false)
	now = now.Add(time.Millisecond)
	send("after registration")
	e.send(SendInput{Agent: agent, Replaces: edited.ID, Text: "revised"})
	check(3, true)
	// No plain prefix remains. Resume at the registration boundary.
	e.send(SendInput{Agent: agent, Replaces: newest.ID, Text: "updated"})
	check(3, true)
	// The newest original expires at this instant. No older edits matter.
	first = now
	send("last plain message")
	now = first.Add(store.Retention)
	check(0, false)
	if !e.s.m.pruneDue.Load() {
		t.Fatal("expired history did not request pruning")
	}
}
