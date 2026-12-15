package node

import (
	"slices"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

// The scheduler may reach a peer it has never observed even when both
// machines have the complete log through other members. Exercise the
// encoded requests, including the case of equal record summaries but
// different membership.
//
// Requirements: N1, T4
func TestFirstContactComparesHeadsBeforeSendingTheLog(t *testing.T) {
	opts := PullOpts{headsFirst: true, Offer: true, WaitMS: MaxWaitMS}
	t.Run("equal", func(t *testing.T) {
		a, b, net, room := pairWithHistory(t)
		for i := range 18 {
			a.change(room, Change{Kind: core.EntryAdd, Target: junkNode(i), Name: "peer", History: true})
		}
		b.pull(room, a.lnode)
		st := b.mustPull(room, a, opts)
		if st.Requests != 1 || st.Given != 0 || st.Same != 1 || net.heard[0].WaitMS != 0 || net.reqBytes[0] > 1024 {
			t.Fatalf("first contact sent %v bytes: %+v", net.reqBytes, st)
		}
	})
	t.Run("server lacks one entry", func(t *testing.T) {
		a, b, net, room := pairWithHistory(t)
		a.change(room, Change{Kind: core.EntryAdd, Target: junkNode(1), Name: "new", History: true})
		st := a.mustPull(room, b, opts)
		if len(net.heard) < 2 || len(net.heard[0].Log.Entries) != 0 || len(net.heard[1].Log.Entries) != 1 ||
			st.Given != 1 || st.Same == 0 || !slices.Contains(b.state(room).Members, junkNode(1)) {
			t.Fatalf("missing entry did not arrive in this exchange: %+v", st)
		}
	})
	t.Run("server lacks our admission", func(t *testing.T) {
		a, b, net, room := pairWithHistory(t)
		c := newPNode(t, net, "c", newLNode(t, "c", lclock()))
		a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "new", History: true})
		c.pin(room, a.lnode)
		c.pull(room, a.lnode)
		st := c.mustPull(room, b, opts)
		if len(net.heard) < 2 || len(net.heard[0].Log.Entries) != 0 || len(net.heard[1].Log.Entries) != 3 ||
			!slices.Contains(b.state(room).Members, c.id) {
			t.Fatalf("missing admission did not arrive in this exchange: %+v", st)
		}
	})
	t.Run("matching heads but local evidence", func(t *testing.T) {
		a, b, net, room := pairWithHistory(t)
		add := a.r.rooms[room].mach.Offer()[1].ID()
		fork := signFork(t, a.lnode, room, add, junkNode(1))
		if _, err := b.r.Receive(t.Context(), room, 0, fork); err != nil {
			t.Fatal(err)
		}
		b.mustPull(room, a, opts)
		_, extra := a.r.rooms[room].logHeads()
		if len(extra) != 1 || len(net.heard[0].Log.Entries) != 3 {
			t.Fatal("first request omitted evidence outside the accepted log")
		}
	})
	t.Run("server removed us", func(t *testing.T) {
		a, b, net, room := pairWithHistory(t)
		a.change(room, Change{Kind: core.EntryRemove, Target: b.id})
		st, err := b.pullFrom(room, a, opts)
		if !isNotMember(err) || len(net.heard) != 2 || st.Requests != 2 || len(net.heard[0].Log.Entries) != 0 ||
			len(net.heard[1].Log.Entries) != 2 || !b.x.muted(room, a.id, net.heard[1].Log.Heads) {
			t.Fatalf("expected one retry and then a mute: %+v, %v", st, err)
		}
	})
}
