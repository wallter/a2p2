package node

import (
	"context"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/wire"
)

func TestReachingTheRoundCapIsCountedNotAnError(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	a.send(room, "alice", "0")
	net.tamper = func(_, _ string, r *wire.PullResponse) {
		if r.Detail != nil {
			a.send(room, "alice", "more")
		}
	}
	st, err := b.pullFrom(room, a, PullOpts{})
	if err != nil || !st.Capped || st.Rounds != pullRoundsPerPull {
		t.Fatalf("pull: %+v %v", st, err)
	}
}

func TestAContinuationThatDoesNotAdvanceEndsQuietly(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	a.send(room, "alice", "x")
	b.mustPull(room, a, PullOpts{})
	a.send(room, "alice", "y")
	net.tamper = func(_, _ string, r *wire.PullResponse) {
		if r.Detail != nil {
			r.Page, r.More = nil, true
		}
	}
	st, err := b.pullFrom(room, a, PullOpts{})
	if err != nil || st.Stalled == 0 {
		t.Fatalf("pull: %+v %v", st, err)
	}
}

func TestANewcomerAndAFullMemberAreIdleAfterOneFruitlessRound(t *testing.T) {
	t.Parallel()
	a, n, net, room := newcomerPair(t)
	n.mustPull(room, a, PullOpts{})
	n.mustPull(room, a, PullOpts{})
	a.mustPull(room, n, PullOpts{})
	for i := 0; i < 2; i++ {
		for _, c := range [][2]*pnode{{n, a}, {a, n}} {
			r0 := len(net.reqBytes)
			st := c[0].mustPull(room, c[1], PullOpts{Offer: true})
			if st.Requests != 1 || st.SeenSame != 1 {
				t.Fatalf("%s from %s, idle: %+v", c[0].name, c[1].name, st)
			}
			if i == 1 {
				t.Logf("%s from %s, idle: %d bytes up, %d down", c[0].name, c[1].name, net.reqBytes[r0], net.respBytes[r0])
			}
		}
	}
	id := a.send(room, "alice", "new on the server")
	if st := n.mustPull(room, a, PullOpts{}); st.SeenSame != 0 || st.Stored != 1 {
		t.Fatalf("after a new record on the server: %+v", st)
	}
	if _, ok := n.held(room, id); !ok {
		t.Fatal("not stored")
	}
	n.mustPull(room, a, PullOpts{})
	n.send(room, "nina", "new on the requester")
	l := capture(net)
	if st := n.mustPull(room, a, PullOpts{Offer: true}); st.SeenSame != 0 || l.reqs[0].Seen != "" {
		t.Fatalf("after a new record on the requester: %+v %+v", st, l.reqs[0])
	}
}

func TestEvidenceAPeerCannotListGoesOnceAndIsNotProgress(t *testing.T) {
	a, b, net, room := pairWithHistory(t)
	add := a.r.rooms[room].mach.Offer()[1].ID()
	var forks [][]byte
	for i := 0; i < 3; i++ {
		forks = append(forks, signFork(t, a.lnode, room, add, junkNode(i)))
	}
	for _, n := range []*pnode{a, b} {
		if _, err := n.r.Receive(context.Background(), room, 0, forks...); err != nil {
			t.Fatal(err)
		}
	}
	if _, ex := a.r.rooms[room].logHeads(); len(ex) != 3 {
		t.Fatalf("evidence: %d", len(ex))
	}
	defer func(v int) { maxLogExtra = v }(maxLogExtra)
	maxLogExtra = 1
	a.register("alice")
	for i := 0; i < 3; i++ {
		if i > 0 {
			a.send(room, "alice", "a continuation")
		}
		l := capture(net)
		st := b.mustPull(room, a, PullOpts{})
		sent := map[string]int{}
		down := 0
		for j, q := range l.reqs {
			for _, e := range q.Log.Entries {
				sent["up "+string(e)]++
			}
			for _, e := range l.resps[j].Log.Entries {
				sent["down "+string(e)]++
				down++
			}
		}
		for k, n := range sent {
			if n > 1 {
				t.Fatalf("pull %d: sent %d times: %.40s", i, n, k)
			}
		}
		if i == 0 && st.Rounds != 1 {
			t.Fatalf("evidence counted as progress: %+v", st)
		}
		if i == 2 && down > 0 {
			t.Fatalf("pull %d: evidence sent again while the peer's heads did not change", i)
		}
	}
}

func TestARefusedOfferIsNotProgress(t *testing.T) {
	t.Parallel()
	a, b, _, room, _, bclock := pairWithClocks(t)
	b.mustPull(room, a, PullOpts{})
	*bclock = bclock.Add(30 * time.Hour)
	id := b.send(room, "bob", "from the future")
	st := b.mustPull(room, a, PullOpts{Offer: true})
	if _, ok := a.held(room, id); ok || st.Offered != 1 {
		t.Fatalf("the offer: %+v", st)
	}
	if st.Rounds != 1 {
		t.Fatalf("a refused offer counted as progress: %+v", st)
	}
}

func TestDuplicateLogEntriesAreNotProgress(t *testing.T) {
	t.Parallel()
	a, b, _, room := pairWithHistory(t)
	b.mustPull(room, a, PullOpts{})
	forgetLog(t, b, room, a.id)
	st := b.mustPull(room, a, PullOpts{})
	if st.Rounds != 1 {
		t.Fatalf("entries a held already counted as progress: %+v", st)
	}
}

func TestARoundThatFirstLearnsUsableDetailIsFollowedByOneOffer(t *testing.T) {
	t.Parallel()
	a, b, _, room := pairWithHistory(t)
	b.mustPull(room, a, PullOpts{})
	a.mustPull(room, b, PullOpts{})
	old := snapshot(t, b)
	id := a.send(room, "alice", "lost by b's restore")
	b.mustPull(room, a, PullOpts{})
	a.mustPull(room, b, PullOpts{})
	restoreFrom(t, b, old)
	st := a.mustPull(room, b, PullOpts{Offer: true})
	if _, ok := b.held(room, id); !ok {
		t.Fatalf("not offered: %+v", st)
	}
}
