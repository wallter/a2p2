package main

import (
	"io"
	"testing"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func TestInboxSaysOnceHowManyRoomPostsExpiredUnreadAndWhereTheyAre(t *testing.T) {
	t.Parallel()
	d := newSyncDaemon(t, nil)
	d.behind.Store(int64(node.RoomWideFor))
	bob := d.registerBob(t)
	alice, err := d.s.Register(t.Context(), "test", "alice", "/w/alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.Levels(t.Context(), bob.ID, "", store.LevelAll); err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.Send(t.Context(), node.SendInput{Agent: alice.ID, Room: "team", Text: "to the room"}); err != nil {
		t.Fatal(err)
	}
	d.behind.Store(0)
	for _, want := range []string{"no unread messages\n(1 older room post: see a2p2 history --room team)\n", "no unread messages\n"} {
		c := newCmd(t.Context(), "inbox")
		c.fs.SetOutput(io.Discard)
		out := &syncOut{}
		c.cl, c.out = d.cl, out
		if err := inbox(c, []string{"--as", "bob", "--room", "team"}); err != nil || out.String() != want {
			t.Fatalf("%q %v, want %q", out.String(), err, want)
		}
	}
}
