package node

import (
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

func TestARoomWithNothingNewIsLeftOutOfTheShortLists(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := t.Context()
	reader, other := e.agent("reader"), e.agent("other")
	room, err := e.s.CreateRoom(ctx, "team")
	if err != nil {
		t.Fatal(err)
	}
	quiet := func(want bool, when string) {
		t.Helper()
		who, err := e.s.Identity(ctx, reader)
		if err != nil {
			t.Fatal(err)
		}
		st, err := e.s.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range who.Rooms {
			if r.Label == "team" && r.Quiet != want || r.ID == e.s.local && r.Quiet {
				t.Fatalf("%s: %+v", when, r)
			}
		}
		for _, r := range st.Rooms {
			if r.ID == e.s.local && r.Quiet {
				t.Fatalf("%s: the local room in status", when)
			}
		}
	}
	quiet(true, "a room with nothing in it")
	if _, err := e.s.Send(ctx, SendInput{Agent: other, Room: room.ID, Text: "@everyone hello"}); err != nil {
		t.Fatal(err)
	}
	quiet(false, "unread mail")
	v, err := e.s.Inbox(ctx, reader, "", InboxOpts{})
	if err != nil || len(v.Entries) != 1 {
		t.Fatal(v, err)
	}
	if _, err := e.s.Seen(ctx, reader, []store.Read{{Key: v.Entries[0].Key, Version: v.Entries[0].Version}}); err != nil {
		t.Fatal(err)
	}
	quiet(true, "all of it read, however recent")
	if _, err := e.s.Levels(ctx, reader, room.ID, store.LevelNone); err != nil {
		t.Fatal(err)
	}
	quiet(false, "read at a level of its own")
}
