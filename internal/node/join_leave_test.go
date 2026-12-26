package node

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

func TestJoinOldInviteCannotUndoALeave(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	ctx := context.Background()
	tok1 := a.invite(room, RoleMember, false)
	j := b.joiner(jn)
	b.preview(j, tok1)
	b.accept(j, tok1, 0)
	a.confirm(a.onlyRequest(room).ID)
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateSigned, "")

	tokX, tokY := a.invite(room, RoleMember, false), a.invite(room, RoleMember, false)
	if p := b.preview(j, tokX); !p.Member {
		t.Fatalf("a member's preview: %+v", p)
	}
	b.accept(j, tokX, 0)
	b.preview(j, tokY)
	if err := b.r.Leave(ctx, room); err != nil {
		t.Fatal(err)
	}
	if _, err := j.JoinAccept(ctx, tokY, previewOf(j, tokY), 0); !errors.Is(err, ErrRoomChanged) {
		t.Fatalf("accept of a preview made before the leave: %v", err)
	}
	if os := b.resume(b.joiner(jn), time.Minute); len(os) != 0 || b.r.rooms[room] != nil {
		t.Fatalf("after the leave: joins %+v, held %v", os, b.r.rooms[room] != nil)
	}
	for _, tok := range []string{tok1, tokX} {
		if _, err := b.joiner(jn).JoinPreview(ctx, tok); !errors.Is(err, ErrInviteUsed) {
			t.Fatalf("an old invite previewed again: %v", err)
		}
	}
}

func TestJoinRejoinWhoseTermsChangedIsRefused(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b, c := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "c", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	ctx := context.Background()
	joinRoom(t, jn, a, b, room, RoleMember, false)
	room2 := a.create("other")
	joinRoom(t, jn, a, c, room2, RoleMember, false)
	if err := b.r.Leave(ctx, room); err != nil {
		t.Fatal(err)
	}
	if err := c.r.Leave(ctx, room2); err != nil {
		t.Fatal(err)
	}

	tok := a.invite(room, RoleAdmin, true)
	jb := b.joiner(jn)
	p := b.preview(jb, tok)
	if !p.Member || p.Role != RoleMember || p.History {
		t.Fatalf("a member's preview: %+v", p)
	}
	a.change(room, Change{Kind: core.EntryAdmin, Target: b.id})
	if o := b.accept(jb, tok, 0); o.State != wire.JoinStateRefused || o.Reason != wire.CodeRevoked {
		t.Fatalf("accept after the terms changed: %+v", o)
	}
	if qs := a.requests(room); len(qs) != 0 {
		t.Fatalf("requests: %+v", qs)
	}

	tok = a.invite(room2, RoleMember, false)
	jc := c.joiner(jn)
	c.preview(jc, tok)
	a.change(room2, Change{Kind: core.EntryRemove, Target: c.id})
	if o := c.accept(jc, tok, 0); o.State != wire.JoinStateRefused || o.Reason != wire.CodeRevoked {
		t.Fatalf("accept of a machine removed since: %+v", o)
	}
	if qs := a.requests(room2); len(qs) != 0 {
		t.Fatalf("requests: %+v", qs)
	}
}

func TestRoomListDropsRequestsForARoomLeftDuringRefresh(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	net := newJoinNet()
	net.serve(a)
	room := a.create("team")
	tok := a.invite(room, RoleMember, false)
	j := b.joiner(net)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	pending, err := a.r.Requests(ctx)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending: %+v %v", pending, err)
	}
	if err := a.r.Leave(ctx, room); err != nil {
		t.Fatal(err)
	}
	_, cards, err := a.r.listWithRequests(pending)
	if err != nil || len(cards) != 0 {
		t.Fatalf("after leaving: %+v %v", cards, err)
	}
}

func TestJoinSignedAnswerReadBeforeALeaveNeverPins(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	tok := a.invite(room, RoleMember, false)
	j := b.joiner(jn)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	a.confirm(a.onlyRequest(room).ID)
	b.m.testHook = func(p string) error {
		if p == "join:pin" {
			b.m.testHook = nil
			b.pin(room, a)
			if err := b.r.Leave(context.Background(), room); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	defer func() { b.m.testHook = nil }()
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateRefused, ReasonJoinLeft)
	if b.r.rooms[room] != nil {
		t.Fatal("a signed answer read before the leave pinned the room after it")
	}
}
