package node

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// clockSurf is a surface whose clock the test moves; alice writes, and bob
// reads the whole room.
func clockSurf(t *testing.T) (e *surfEnv, alice, bob string, pass func(time.Duration)) {
	t.Helper()
	e = newSurf(t)
	start := time.Now()
	var passed atomic.Int64 // an open wait reads the clock too
	e.now = func() time.Time { return start.Add(time.Duration(passed.Load())) }
	e.restart()
	alice, bob = e.agent("alice"), e.agent("bob")
	e.level(bob, "", store.LevelAll)
	return e, alice, bob, func(d time.Duration) { passed.Add(int64(d)) }
}

func TestEveryCountLeavesAnExpiredPostOut(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, alice, bob, pass := clockSurf(t)
	e.send(SendInput{Agent: alice, Text: "expires"})
	check := func(want int) {
		t.Helper()
		id, err := e.s.Identity(ctx, bob)
		if err != nil || id.Rooms[0].Unread != want {
			t.Fatalf("whoami %+v %v, want %d", id.Rooms, err, want)
		}
		if u, err := e.s.Unread(ctx, bob, "", true); err != nil || u.Count != want || len(u.First) != want {
			t.Fatalf("hook %+v %v, want %d", u, err, want)
		}
		if n := e.s.newMail(ctx, bob, "", nil); (n != "") != (want > 0) {
			t.Fatalf("new mail %q, want %d", n, want)
		}
		if v := e.wait(bob, WaitOpts{Signal: true}); v.Unread != want {
			t.Fatalf("a wait reports %d, want %d", v.Unread, want)
		}
	}
	check(1)
	pass(RoomWideFor)
	check(0)
	e.send(SendInput{Agent: alice, Text: "fresh"})
	check(1)
}

func TestAnExpiryEndsNoOpenWaitAndWakesNoLaterOne(t *testing.T) {
	t.Parallel()
	e, alice, bob, pass := clockSurf(t)
	e.send(SendInput{Agent: alice, Text: "expires"})
	pass(time.Hour)
	e.send(SendInput{Agent: alice, Text: "stays a while"})
	v := e.wait(bob, WaitOpts{})
	if v.Unread != 2 {
		t.Fatalf("reported %d", v.Unread)
	}
	e.printed(bob, v)
	ch := make(chan WaitView, 1)
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		v, _ := e.s.WaitMail(ctx, bob, "", WaitOpts{InboxOpts: InboxOpts{Wait: time.Minute}})
		ch <- v
	}()
	x := e.waiterAfter(bob, nil)
	pass(RoomWideFor - time.Hour)
	// Look again, as any change for bob makes it do.
	e.s.m.wakes.touchInbox(e.s.LocalRoom(), "bob")
	e.waiterAfter(bob, x)
	select {
	case v := <-ch:
		t.Fatalf("the wait ended: %+v", v)
	default:
	}
	cancel()
	<-ch
	if v := e.wait(bob, WaitOpts{}); v.Unread != 0 {
		t.Fatalf("a new wait reports %d", v.Unread)
	}
	last := e.send(SendInput{Agent: alice, Text: "fresh"})
	if v := e.wait(bob, WaitOpts{}); v.Unread != 1 || v.Entries[0].ID != last.ID {
		t.Fatalf("fresh mail: %+v", v)
	}
}

func TestAnAgentIsToldOnceHowManyPostsExpiredUnread(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, alice, bob, pass := clockSurf(t)
	person := e.s.HumanID()
	older := func(agent string, want int) []Entry {
		t.Helper()
		v := e.look(agent, InboxOpts{Older: true})
		if v.Older != want {
			t.Fatalf("%s: %d older, want %d", agent, v.Older, want)
		}
		return v.Entries
	}
	shown := e.send(SendInput{Agent: alice, Text: "shown"})
	older(bob, 0)
	gone := e.send(SendInput{Agent: alice, Text: "withdrawn"})
	for range 3 {
		e.send(SendInput{Agent: alice, Text: "expires"})
	}
	e.send(SendInput{Agent: alice, Replaces: gone.ID}) // withdraws it
	pass(RoomWideFor)
	brief := e.send(SendInput{Agent: alice, Text: "brief", To: []string{bob}})

	// Only a plain read says it, and only that ends it.
	for _, o := range []InboxOpts{{}, {Older: true, From: []string{"alice"}}, {Older: true, Wait: time.Second}} {
		if v := e.look(bob, o); v.Older != 0 {
			t.Fatalf("%+v says %d older", o, v.Older)
		}
	}
	older(bob, 3)
	older(bob, 0)
	res, err := e.s.Seen(ctx, bob, []store.Read{{Key: brief.ID, Version: brief.ID}, {Key: shown.ID, Version: shown.ID}})
	if err != nil || !res[0].Confirmed || !res[1].Confirmed {
		t.Fatalf("%+v %v", res, err)
	}
	e.restart()
	older(bob, 0)
	older(person, 0)

	// A confirmation that passes them says nothing.
	brief = e.send(SendInput{Agent: alice, Text: "brief", To: []string{bob}})
	e.send(SendInput{Agent: alice, Text: "expires too"})
	pass(RoomWideFor)
	older(bob, 0)
	confirm := []store.Read{{Key: brief.ID, Version: brief.ID}}
	if _, err := e.s.Seen(ctx, bob, confirm); err != nil {
		t.Fatal(err)
	}
	older(bob, 0)

}

func TestAWaitSaysWhatExpiredBehindTheMailItConfirms(t *testing.T) {
	t.Parallel()
	e, alice, bob, pass := clockSurf(t)
	for range 5 {
		e.send(SendInput{Agent: alice, Text: "post"})
	}
	e.printed(bob, e.wait(bob, WaitOpts{InboxOpts: InboxOpts{Limit: 2}}))
	pass(RoomWideFor)
	e.send(SendInput{Agent: alice, Text: "fresh"})
	if v := e.wait(bob, WaitOpts{Confirm: true, InboxOpts: InboxOpts{Older: true}}); v.Unread != 1 || v.Older != 3 {
		t.Fatalf("%+v", v)
	}
}
