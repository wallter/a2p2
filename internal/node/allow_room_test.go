package node

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// A machine that was removed, a room with a second admin and a log not
// caught up with leave the join to the person; once caught up, the next
// look approves it, within its invite's 10 minutes.
func TestAllowWaitsForThePersonWhenTheRoomSaysSo(t *testing.T) {
	clock, jn, a, b, room := allowPair(t)
	ctx := context.Background()
	joinRoom(t, jn, a.lnode, b.lnode, room, RoleMember, false)
	a.change(room, Change{Kind: core.EntryRemove, Target: b.id})
	_, err := a.s.OfferAllow(ctx, AllowAsk{Room: room, Machines: []string{b.id}, Listen: "0.0.0.0:7423"})
	wantRefusal(t, "a removed machine named", err, ErrorNotAllowed, "is, or was, a member")
	pa := a.give(AllowAsk{Room: room, Places: 2})
	a.netOn()
	accept := func(n *lnode) {
		t.Helper()
		tok, j := a.allowedInvite(room), n.joiner(jn)
		n.preview(j, tok)
		n.accept(j, tok, 0)
	}
	accept(b.lnode)
	if x := a.record(pa.ID); x.Used != 0 || x.Refusal != whyKnown {
		t.Fatalf("the removed machine: %+v", x)
	}
	if _, err := a.r.Confirm(ctx, a.onlyRequest(room).ID, false, ConfirmOpts{}); err != nil {
		t.Fatal(err)
	}
	c, d := newLNode(t, "c", clock), newLNode(t, "d", clock)
	accept(c)
	wantUsed(t, a, pa.ID, 1, "")
	a.again() // not caught up with c's copy since this start
	accept(d)
	if x := a.record(pa.ID); x.Used != 1 || x.Refusal != whyNotCaughtUp {
		t.Fatalf("not caught up: %+v", x)
	}
	refusals := a.record(pa.ID).Refusals
	a.settle()
	if got := a.record(pa.ID).Refusals; got != refusals {
		t.Fatalf("the same answer was noted again: %d, %d", refusals, got)
	}
	a.r.rooms[room].pulled = true
	a.settle()
	wantUsed(t, a, pa.ID, 2, store.EndedUsed)
	a.change(room, Change{Kind: core.EntryAdmin, Target: c.id})
	_, err = a.s.OfferAllow(ctx, AllowAsk{Room: room, Listen: "0.0.0.0:7423"})
	wantRefusal(t, "a second admin", err, ErrorNotAllowed, "one admin is this computer")
}

// A person's own acts end a permission: a second one for the room, a
// removal, leaving the room. A join they confirm themselves has the place
// its invite was for.
func TestAllowEndedByThePersonsOwnActs(t *testing.T) {
	clock, jn, a, b, room := allowPair(t)
	ctx := context.Background()
	first := a.give(AllowAsk{Room: room})
	second := a.give(AllowAsk{Room: room})
	wantUsed(t, a, first.ID, 0, store.EndedReplaced)
	a.netOn()
	tok, j := a.allowedInvite(room), b.joiner(jn)
	hook(t, "allow:sign", func() error { return errors.New("not now") })
	b.preview(j, tok)
	b.accept(j, tok, 0)
	a.confirm(a.onlyRequest(room).ID)
	wantUsed(t, a, second.ID, 1, store.EndedUsed)
	if got := a.text(second.ID); !strings.Contains(got, "confirmed by you") {
		t.Fatalf("record:\n%s", got)
	}
	a.r.rooms[room].pulled = true
	third := a.give(AllowAsk{Room: room})
	a.change(room, Change{Kind: core.EntryRemove, Target: b.id})
	wantUsed(t, a, third.ID, 0, store.EndedRemoval)
	fourth := a.give(AllowAsk{Room: room})
	*clock = clock.Add(time.Minute)
	if err := a.s.Leave(ctx, room); err != nil {
		t.Fatal(err)
	}
	wantUsed(t, a, fourth.ID, 0, store.EndedLeft)
}
