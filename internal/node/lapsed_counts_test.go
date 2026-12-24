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
		for _, o := range []InboxOpts{{Mark: true}, {Mark: true, SignalOnly: true}} {
			if v := e.look(bob, o); v.Unread != want {
				t.Fatalf("wait %+v reports %d, want %d", o, v.Unread, want)
			}
		}
		if v := e.look(bob, InboxOpts{Snapshot: true}); len(v.Entries) != want {
			t.Fatalf("snapshot %+v, want %d", v.Entries, want)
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
	if v := e.lookCommit(bob, InboxOpts{Mark: true}); v.Unread != 2 {
		t.Fatalf("reported %d", v.Unread)
	}
	a, cancel := e.armOpts(bob, InboxOpts{Mark: true})
	pass(RoomWideFor - time.Hour)
	// Look again, as any change for bob makes it do.
	e.s.m.wakes.touchInbox(e.s.LocalRoom(), "bob")
	e.waiterAfter(bob, a.x)
	a.still(t)
	cancel()
	if v := e.lookCommit(bob, InboxOpts{Mark: true}); v.Unread != 0 {
		t.Fatalf("a new wait reports %d", v.Unread)
	}
	last := e.send(SendInput{Agent: alice, Text: "fresh"})
	if v := e.lookCommit(bob, InboxOpts{Mark: true}); v.Unread != 1 || v.Newest.ID != last.ID {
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
	for _, o := range []InboxOpts{{}, {Older: true, Snapshot: true}, {Older: true, Mark: true}, {Older: true, From: []string{"alice"}}, {Older: true, Wait: time.Second}} {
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

	// Behind unread mail it is said once that is confirmed, by a call that reads on.
	brief = e.send(SendInput{Agent: alice, Text: "brief", To: []string{bob}})
	e.send(SendInput{Agent: alice, Text: "expires too"})
	pass(RoomWideFor)
	older(bob, 0)
	confirm := []store.Read{{Key: brief.ID, Version: brief.ID}}
	if _, next, err := e.s.SeenNext(ctx, bob, confirm, "", InboxOpts{Older: true}); err != nil || next.Older != 1 {
		t.Fatalf("%+v %v", next, err)
	}
	older(bob, 0)

	// Best effort: a plain confirmation that passes them says nothing.
	e.send(SendInput{Agent: alice, Text: "expires unsaid"})
	pass(RoomWideFor)
	brief = e.send(SendInput{Agent: alice, Text: "brief", To: []string{bob}})
	e.look(bob, InboxOpts{})
	if _, err := e.s.Seen(ctx, bob, []store.Read{{Key: brief.ID, Version: brief.ID}}); err != nil {
		t.Fatal(err)
	}
	older(bob, 0)
}

func TestAPageCutShortAndReadOnDaysLaterStillSaysWhatExpiredMeanwhile(t *testing.T) {
	t.Parallel()
	e, alice, bob, pass := clockSurf(t)
	for range 5 {
		e.send(SendInput{Agent: alice, Text: "post"})
	}
	v := e.look(bob, InboxOpts{Limit: 2})
	pass(RoomWideFor)
	var reads []store.Read
	for _, x := range v.Entries {
		reads = append(reads, store.Read{Key: x.Key, Version: x.Version})
	}
	res, next, err := e.s.SeenNext(context.Background(), bob, reads, "", InboxOpts{Older: true})
	if err != nil || !res[0].Confirmed || !res[1].Confirmed || next.Older != 3 || len(next.Entries) != 0 {
		t.Fatalf("%+v %+v %v", res, next, err)
	}
}
