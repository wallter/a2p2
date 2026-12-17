package node

import (
	"context"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// manyStreams has one member write from more machines' worth of unlinked
// streams than a grant carries heads, and hands each record to a. It
// returns what a made of them, in order.
func manyStreams(t *testing.T, a, c *lnode, room string, n int) []store.Outcome {
	t.Helper()
	var outs []store.Outcome
	for i := 0; i < n; i++ {
		x := newLNodeAs(t, "c"+string(rune('a'+i)), "c", a.clock)
		x.pin(room, a)
		x.pull(room, a)
		x.register("carol")
		x.send(room, "carol", "hi")
		for _, r := range x.records(room) {
			if r.Author() == c.id {
				outs = append(outs, a.take(r))
			}
		}
	}
	return outs
}

func admitWithHistory(t *testing.T, a *lnode, room, name string) error {
	t.Helper()
	e := newLNode(t, "e"+name, a.clock)
	q := a.propose(room, Change{Kind: core.EntryAdd, Target: e.id, Name: name, History: true})
	_, err := a.r.Confirm(context.Background(), q.ID, true, ConfirmOpts{})
	return err
}

// A member that writes more unlinked streams than the head bound cannot
// make an admission fail: the streams past the bound are refused as
// too_many_heads and the grant carries the heads that were stored.
func TestAMemberWithTooManyUnlinkedStreamsCannotBlockAnAdmission(t *testing.T) {
	a, _, room := twoAdmins(t)
	c := newLNode(t, "c", a.clock)
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "sea"})
	outs := manyStreams(t, a, c, room, maxHeadsPerAuthor+3)
	for i, o := range outs {
		want := store.OutcomeStored
		if i >= maxHeadsPerAuthor {
			want = store.OutcomeTooManyHeads
		}
		if o != want {
			t.Fatalf("stream %d: %s, want %s", i, o, want)
		}
	}
	if err := admitWithHistory(t, a, room, "one"); err != nil {
		t.Fatalf("admission with a member at the head bound: %v", err)
	}
}

// Removing a member whose streams hit the bound leaves the room open to
// admissions, as before the removal.
func TestRemovingAMemberAtTheHeadBoundLeavesAdmissionsOpen(t *testing.T) {
	a, _, room := twoAdmins(t)
	c := newLNode(t, "c", a.clock)
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "sea"})
	manyStreams(t, a, c, room, maxHeadsPerAuthor+1)
	a.change(room, Change{Kind: core.EntryRemove, Target: c.id})
	if err := admitWithHistory(t, a, room, "two"); err != nil {
		t.Fatalf("admission after removing the member: %v", err)
	}
	if err := admitWithHistory(t, a, room, "three"); err != nil {
		t.Fatalf("a second admission: %v", err)
	}
}
