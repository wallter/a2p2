package node

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func waitingJoin(t *testing.T, a, b *allowSide, room string) (tok string, now func()) {
	t.Helper()
	hook(t, a.m, "allow:sign", func() error { return errors.New("not now") })
	tok = a.allowedInvite(room)
	if o, err := b.s.AllowedJoin(context.Background(), "codex-b", tok, 0); err != nil || o.State != wire.JoinStateAccepted {
		t.Fatalf("the join: %+v %v", o, err)
	}
	return tok, func() {
		t.Helper()
		a.m.testHook = nil
		a.settle()
		wantNodes(t, "members", a.state(room).Members, a.id, b.id)
	}
}

func TestAllowJoinSignedWhileAwayIsFollowedAfterItsInviteExpired(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock, _, a, b, room := allowPair(t)
	_, pb := ready(t, a, b, room)
	_, sign := waitingJoin(t, a, b, room)
	sign()
	*clock = clock.Add(4 * 24 * time.Hour)
	b.again()
	if n, _ := LoadNetwork(ctx, b.st); n.State != NetworkOutbound {
		t.Fatalf("networking is %s while a join has no outcome", n.State)
	}
	if _, err := b.s.j.Resume(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if x := b.record(pb.ID); x.Used != 1 {
		t.Fatalf("the join was not counted: %+v", x)
	}
	wantNodes(t, "members as b holds them", b.state(room).Members, a.id, b.id)
	b.settle()
	if n, _ := LoadNetwork(ctx, b.st); n.State != NetworkOutbound {
		t.Fatalf("networking is %s after the join", n.State)
	}
}

func TestAllowNetworkingGoesOffOnceALateJoinIsRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock, _, a, b, room := allowPair(t)
	ready(t, a, b, room)
	waitingJoin(t, a, b, room)
	*clock = clock.Add(4 * 24 * time.Hour)
	a.settle()
	b.again()
	if _, err := b.s.j.Resume(ctx, 0); err != nil {
		t.Fatal(err)
	}
	b.settle()
	if n, _ := LoadNetwork(ctx, b.st); n.State != NetworkOff {
		t.Fatalf("networking is %s", n.State)
	}
}

func TestAllowResumedJoinNamingAnotherMachineDialsNobody(t *testing.T) {
	t.Parallel()
	clock, jn, a, b, room := allowPair(t)
	ready(t, a, b, room)
	tok, _ := waitingJoin(t, a, b, room)
	c := newAllowSide(t, "c", clock, jn)
	x := mustToken(t, tok)
	x.Fingerprint = mustToken(t, c.invite(c.create("trap"), RoleMember, false)).Fingerprint
	x.Addrs = []string{addrOf(c.lnode)}
	other, err := core.EncodeToken(x)
	if err != nil {
		t.Fatal(err)
	}
	before := b.dials
	_, err = b.allowedJoin(other)
	wantRefusal(t, "another machine", err, ErrorNotAllowed, c.id)
	if b.dials != before {
		t.Fatalf("%d dials", b.dials-before)
	}
}

func TestAllowJoinRefusesALogThatGivesMoreThanThePreview(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, _, a, b, room := allowPair(t)
	_, pb := ready(t, a, b, room)
	_, sign := waitingJoin(t, a, b, room)
	sign()
	a.change(room, Change{Kind: core.EntryAdmin, Target: b.id})
	os, err := b.s.j.Resume(ctx, 0)
	if err != nil || len(os) != 1 || os[0].State != wire.JoinStateRefused || os[0].Reason != ReasonGaveMore {
		t.Fatalf("outcome: %+v %v", os, err)
	}
	if _, ok := b.r.rooms[room]; ok {
		t.Fatal("the room is held here")
	}
	if x := b.record(pb.ID); x.Used != 0 || !strings.Contains(x.Refusal, ReasonGaveMore) {
		t.Fatalf("record: %+v", x)
	}
}

func TestAllowRoomThatGaveMoreIsDroppedAfterARestartToo(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, _, a, b, room := allowPair(t)
	ready(t, a, b, room)
	_, sign := waitingJoin(t, a, b, room)
	sign()
	a.change(room, Change{Kind: core.EntryAdmin, Target: b.id})
	hook(t, b.m, "join:verify", func() error { return errors.New("stopped") })
	if _, err := b.s.j.Resume(ctx, 0); err == nil || b.r.rooms[room] == nil {
		t.Fatalf("not stopped with the log applied: %v", err)
	}
	b.m.testHook = nil
	b.again()
	if _, err := b.s.j.Resume(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if b.r.rooms[room] != nil {
		t.Fatal("the room is held here")
	}
}

func TestAllowAgentIsToldOfAJoinThatEndedMeanwhile(t *testing.T) {
	t.Parallel()
	_, _, a, b, room := allowPair(t)
	_, pb := ready(t, a, b, room)
	tok, sign := waitingJoin(t, a, b, room)
	sign()
	if _, err := b.s.j.Resume(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	wantUsed(t, b, pb.ID, 1, store.EndedUsed)
	if o, err := b.allowedJoin(tok); err != nil || o.State != wire.JoinStateSigned || o.Room != room || o.Role != RoleMember {
		t.Fatalf("asked again: %+v %v", o, err)
	}
}

func TestAllowDeclinedJoinIsInTheRecord(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, _, a, b, room := allowPair(t)
	_, pb := ready(t, a, b, room)
	waitingJoin(t, a, b, room)
	if err := b.s.DismissAllow(ctx, pb.ID, b.record(pb.ID).Rev); err != nil {
		t.Fatal(err)
	}
	if _, err := a.r.Confirm(ctx, a.onlyRequest(room).ID, false, ConfirmOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.s.j.Resume(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if x := b.record(pb.ID); x.Used != 0 || !x.Shown() || !strings.Contains(x.Refusal, wire.CodeDeclined) {
		t.Fatalf("record: %+v", x)
	}
}

func TestAllowNetworkingStaysForAJoinUnderAnotherPermission(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock, _, a, b, room := allowPair(t)
	a.give(AllowAsk{Room: room, Machines: []string{b.id}})
	a.netOn()
	b.give(AllowAsk{Join: true, Machines: []string{strings.Repeat("cd", 32)}})
	b.netOn()
	b.give(AllowAsk{Join: true, Machines: []string{a.id}})
	waitingJoin(t, a, b, room)
	*clock = clock.Add(4 * time.Hour)
	b.settle()
	if n, _ := LoadNetwork(ctx, b.st); n.State != NetworkOutbound {
		t.Fatalf("networking is %s", n.State)
	}
}

func TestAllowJoinOvertakenByAnotherOfTheSameRoomEnds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, jn, a, b, room := allowPair(t)
	ready(t, a, b, room)
	_, sign := waitingJoin(t, a, b, room)
	sign()
	j, tok := b.joiner(jn), a.invite(room, RoleMember, false)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	a.confirm(a.onlyRequest(room).ID)
	if _, err := j.Resume(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if js, err := b.st.Joins(ctx, store.JoinAccepted); err != nil || len(js) != 0 {
		t.Fatalf("still waiting: %+v %v", js, err)
	}
	wantNodes(t, "members as b holds them", b.state(room).Members, a.id, b.id)
}

func TestAllowLostAcceptIsNotSentAgainAfterTheEnd(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock, _, a, b, room := allowPair(t)
	a.give(AllowAsk{Room: room, Machines: []string{b.id}})
	b.give(AllowAsk{Join: true, Machines: []string{a.id}, Lasts: 5 * time.Minute})
	a.netOn()
	b.netOn()
	tok := a.allowedInvite(room)
	hook(t, a.m, "join:accept", func() error { return errors.New("lost") })
	if o, err := b.allowedJoin(tok); err == nil {
		t.Fatalf("the accept was not lost: %+v", o)
	}
	a.m.testHook = nil
	*clock = clock.Add(6 * time.Minute)
	_, err := b.allowedJoin(tok)
	wantRefusal(t, "asked again", err, ErrorNotAllowed, store.EndedTime)
	if qs, _ := a.r.Requests(ctx); len(qs) != 0 {
		t.Fatalf("the accept was sent: %+v", qs)
	}
}

func TestAllowJoinCutOffAfterItsPinCompletesAtTheNextStart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, _, a, b, room := allowPair(t)
	_, pb := ready(t, a, b, room)
	_, sign := waitingJoin(t, a, b, room)
	sign()
	hook(t, b.m, "join:verify", func() error { return errors.New("cut off") })
	if _, err := b.s.j.Resume(ctx, 0); err == nil {
		t.Fatal("not cut off")
	}
	b.m.testHook = nil
	delete(b.r.rooms, room)
	if _, err := b.s.j.Resume(ctx, 0); err != nil {
		t.Fatal(err)
	}
	b.again()
	if _, err := b.s.j.Resume(ctx, 0); err != nil {
		t.Fatal(err)
	}
	wantUsed(t, b, pb.ID, 1, store.EndedUsed)
	wantNodes(t, "members as b holds them", b.state(room).Members, a.id, b.id)
}

func TestAllowAgentIsToldOfAJoinWhoseRoomWasLeft(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, _, a, b, room := allowPair(t)
	ready(t, a, b, room)
	tok, sign := waitingJoin(t, a, b, room)
	sign()

	hook(t, b.m, "join:verify", func() error { return errors.New("cut off") })
	if _, err := b.s.j.Resume(ctx, 0); err == nil {
		t.Fatal("the run was not cut off")
	}
	b.m.testHook = nil

	if err := b.r.Leave(ctx, room); err != nil {
		t.Fatal(err)
	}

	o, err := b.s.AllowedJoin(ctx, "codex-b", tok, 0)
	if err != nil {
		t.Fatalf("the join asked again: %v", err)
	}
	if o.State != wire.JoinStateRefused {
		t.Fatalf("the join asked again after its room was left: state %q reason %q, want %s",
			o.State, o.Reason, wire.JoinStateRefused)
	}
}
