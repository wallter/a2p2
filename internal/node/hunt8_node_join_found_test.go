package node

// Found by the eighth hunt, and decided the other way (PROTOCOL 5.3
// corrected): a room whose log holds fork evidence -- one admin signed two
// entries at one position, as a restored backup does -- is joinable. The
// joiner refuses the fork as every member does and keeps it as evidence;
// its state rests on the entries it accepted, every head among them, so
// the join succeeds and the joiner agrees with the admin machine on who is
// a member and an admin. Failing the join would leave such a room unable
// to take anyone ever again.

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
)

func TestARoomWhoseLogHoldsForkEvidenceCanBeJoined(t *testing.T) {
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	c, d, e := newLNode(t, "c", clock), newLNode(t, "d", clock), newLNode(t, "e", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdmin, Target: b.id, Name: "bee"})
	b.pin(room, a)
	b.pull(room, a)
	// b adds d, then signs a second entry at that position, as a restored
	// backup would: b refuses it and keeps it as evidence.
	addD := b.change(room, Change{Kind: core.EntryAdd, Target: d.id, Name: "dee"})
	fork := signFork(t, b, room, addD.Entry, e.id)
	if res, err := b.r.Receive(context.Background(), room, 0, fork); err != nil ||
		res[0].Disposition != members.Refused || res[0].Reason != members.ReasonForkRefused {
		t.Fatalf("b's own fork: %+v %v", res, err)
	}
	// a pulls from b and keeps the evidence too, so a's log now holds a
	// refused entry, which its signed answers page to a joiner.
	refused := 0
	for _, x := range a.pull(room, b) {
		if x.Disposition == members.Refused && x.Reason == members.ReasonForkRefused {
			refused++
		}
	}
	if refused != 1 {
		t.Fatalf("a kept %d refused entries, want the fork as evidence", refused)
	}
	// c joins a's room: preview, accept, a's person confirms, and c reads
	// the signed log, which holds the fork and so an entry c refuses.
	tok := a.invite(room, RoleMember, false)
	j := c.joiner(jn)
	c.preview(j, tok)
	if o := c.accept(j, tok, 0); o.State != JoinStateAccepted {
		t.Fatalf("accept: %+v", o)
	}
	a.confirm(a.onlyRequest(room).ID)
	outs := c.resume(j, time.Minute)
	if len(outs) != 1 || outs[0].State != JoinStateSigned {
		t.Fatalf("join outcome %+v: a room with fork evidence must stay joinable", outs)
	}
	sa, sc := a.state(room), c.state(room)
	if !slices.Contains(sc.Members, c.id) || !slices.Equal(sa.Members, sc.Members) || !slices.Equal(sa.Admins, sc.Admins) {
		t.Fatalf("after the join: a %v %v, c %v %v", sa.Members, sa.Admins, sc.Members, sc.Admins)
	}
}
