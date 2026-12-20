package node

import (
	"slices"
	"testing"
	"time"
)

func TestInboxRoomsAndWaitShareOneSelection(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := t.Context()
	team, err := e.s.CreateRoom(ctx, "team")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.s.CreateRoom(ctx, "outside"); err != nil {
		t.Fatal(err)
	}
	alice, bob := e.agent("alice"), e.agent("bob")
	send := func(room string) string {
		return e.send(SendInput{Agent: alice, Room: room, Text: room, To: []string{bob}}).ID
	}
	rooms := []string{"team", "local", team.ID}
	a, cancel := e.armOpts(bob, InboxOpts{Rooms: rooms, Mark: true})
	defer cancel()
	send("outside")
	if a.woken() {
		t.Fatal("unselected room woke the waiter")
	}
	target := "team"
	if a.x.mail.room == team.ID {
		target = "local"
	}
	id := send(target)
	if !a.woken() {
		t.Fatal("additional room did not signal the waiter")
	}
	select {
	case r := <-a.ch:
		if r.err != nil || r.v.Unread != 1 || r.v.Newest == nil || r.v.Newest.ID != id {
			t.Fatalf("wait: %+v %v", r.v, r.err)
		}
		if _, err := e.s.CommitMark(bob, r.v.Mark); err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("selected room failed to wake waiter")
	}
	if v := e.look(bob, InboxOpts{Rooms: []string{"local", team.ID}, Mark: true}); v.Unread != 0 {
		t.Fatal("room order changed the wait key")
	}
	if v := e.look(bob, InboxOpts{Rooms: []string{target, "outside"}, Mark: true}); v.Unread != 2 {
		t.Fatal("distinct waits shared a key")
	}
	other := "local"
	if target == "local" {
		other = "team"
	}
	otherID := send(other)
	for _, snapshot := range []bool{false, true} {
		v := e.look(bob, InboxOpts{Rooms: rooms, Snapshot: snapshot})
		if got := ids(v.Entries); len(got) != 2 || !slices.Contains(got, id) || !slices.Contains(got, otherID) {
			t.Fatalf("snapshot=%v: %+v", snapshot, v)
		}
	}
	if v := e.look(bob, InboxOpts{Rooms: rooms, Limit: 1}); len(v.Entries) != 1 || v.More != 1 {
		t.Fatalf("page: %+v", v)
	}
	if len(e.inbox(bob)) != 3 {
		t.Fatal("expected all three rooms unread")
	}
	for _, o := range []InboxOpts{{Rooms: []string{"team", "unknown"}}, {Rooms: []string{"local", ""}}, {Rooms: rooms, Thread: id}, {Rooms: rooms, Level: "none"}} {
		if _, err := e.s.Inbox(ctx, bob, "", o); err == nil {
			t.Fatalf("accepted %+v", o)
		}
	}
	if _, err := e.s.Inbox(ctx, bob, "local", InboxOpts{Rooms: rooms}); err == nil {
		t.Fatal("accepted room and rooms")
	}
}

func TestInboxRoomSelectorsBeforeResolution(t *testing.T) {
	t.Parallel()
	names, err := inboxRoomNames([]string{"team", "local", "team"})
	if err != nil || !slices.Equal(names, []string{"local", "team"}) {
		t.Fatalf("names %v, error %v", names, err)
	}
	e := newSurf(t)
	bob := e.agent("bob")
	for _, rooms := range [][]string{{"unknown", ""}, {" "}, slices.Repeat([]string{"unknown"}, MaxInboxRooms+1)} {
		_, err := e.s.Inbox(t.Context(), bob, "", InboxOpts{Rooms: rooms})
		if u, ok := err.(*UserError); !ok || u.Code != ErrorInvalid {
			t.Fatalf("rooms %v: %v", rooms, err)
		}
	}
}
