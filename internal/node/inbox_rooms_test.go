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
	ch := make(chan WaitView, 1)
	go func() {
		v, err := e.s.WaitMail(ctx, bob, "", WaitOpts{InboxOpts: InboxOpts{Rooms: rooms, Wait: time.Minute}})
		if err != nil {
			t.Error(err)
		}
		ch <- v
	}()
	x := e.waiterAfter(bob, nil)
	send("outside")
	if isClosed(x) {
		t.Fatal("unselected room woke the waiter")
	}
	target, other := "team", "local"
	if x.mail.room == team.ID {
		target, other = other, target
	}
	id := send(target)
	if !isClosed(x) {
		t.Fatal("additional room did not signal the waiter")
	}
	v := <-ch
	if v.Unread != 1 || len(v.Entries) != 1 || v.Entries[0].ID != id {
		t.Fatalf("wait: %+v", v)
	}
	e.printed(bob, v)
	if v := e.wait(bob, WaitOpts{InboxOpts: InboxOpts{Rooms: []string{"local", team.ID}}}); v.Unread != 0 {
		t.Fatal("the same mail was reported twice")
	}
	if v := e.wait(bob, WaitOpts{InboxOpts: InboxOpts{Rooms: []string{target, "outside"}}}); v.Unread != 1 {
		t.Fatalf("a room no wait covered yet: %+v", v)
	}
	otherID := send(other)
	if got := ids(e.look(bob, InboxOpts{Rooms: rooms}).Entries); len(got) != 2 || !slices.Contains(got, id) || !slices.Contains(got, otherID) {
		t.Fatalf("a read after a wait: %v", got)
	}
	if v := e.look(bob, InboxOpts{Rooms: rooms, Limit: 1}); len(v.Entries) != 1 || v.More != 1 {
		t.Fatalf("page: %+v", v)
	}
	if len(e.inbox(bob)) != 3 {
		t.Fatal("expected all three rooms unread")
	}
	for _, o := range []InboxOpts{{Rooms: []string{"team", "unknown"}}, {Rooms: []string{"local", ""}}} {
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
