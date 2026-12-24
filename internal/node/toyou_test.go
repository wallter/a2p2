package node

import (
	"context"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

func TestUnreadCountsSayHowMuchIsForTheAgentAndHowMuchToTheRoom(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	e.level(bob, "", store.LevelAll)
	first := e.send(SendInput{Agent: alice, Text: "for you, first", To: []string{bob}})
	for range 4 {
		e.send(SendInput{Agent: alice, Text: "to the room"})
	}
	for range 2 {
		e.send(SendInput{Agent: alice, Text: "for you", To: []string{alice, bob}})
	}
	check := func(unread, toYou int) {
		t.Helper()
		id, err := e.s.Identity(ctx, bob)
		if err != nil || id.Rooms[0].Unread != unread || id.Rooms[0].ToYou != toYou {
			t.Fatalf("identity %+v %v, want %d and %d", id.Rooms, err, unread, toYou)
		}
		u, err := e.s.Unread(ctx, bob, "", false)
		if err != nil || u.Count != unread || u.ToYou != toYou || u.Rooms[0].Count != unread || u.Rooms[0].ToYou != toYou {
			t.Fatalf("unread %+v %v, want %d and %d", u, err, unread, toYou)
		}
	}
	check(7, 3)
	if v := e.wait(bob, WaitOpts{Signal: true}); v.Unread != 7 || v.ToYou != 3 {
		t.Fatalf("a wait reports %d, %d for the agent", v.Unread, v.ToYou)
	}
	for limit, want := range map[int][2]int{1: {6, 2}, 5: {2, 2}, 6: {1, 1}, 7: {0, 0}} {
		if v := e.look(bob, InboxOpts{Limit: limit}); v.More != want[0] || v.MoreToYou != want[1] {
			t.Fatalf("after %d: %d more, %d for the agent, want %v", limit, v.More, v.MoreToYou, want)
		}
	}
	e.read(bob)
	e.send(SendInput{Agent: alice, Replaces: first.ID, Text: "for you, edited"})
	check(1, 1)

	// Level none counts no new mail, but a notice of mail read before it does.
	e.level(bob, "", store.LevelNone)
	e.send(SendInput{Agent: alice, Text: "for you", To: []string{bob}})
	check(1, 1)
	id, err := e.s.Identity(ctx, bob)
	if err != nil || id.Rooms[0].SplitUnread() != "1 unread (for you)" {
		t.Fatalf("%q %v", id.Rooms[0].SplitUnread(), err)
	}
	e.read(bob)
	if id, err = e.s.Identity(ctx, bob); err != nil || id.Rooms[0].SplitUnread() != "" {
		t.Fatalf("%q %v", id.Rooms[0].SplitUnread(), err)
	}
}
