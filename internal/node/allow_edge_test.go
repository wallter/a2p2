package node

// Tests of setup permissions (D98) for what the review of the code found:
// answers that come late, and tokens and logs that say something else.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// waitingJoin has b accept an invite of a, under both permissions, which a
// does not sign yet; now signs it.
func waitingJoin(t *testing.T, a, b *allowSide, room string) (tok string, now func()) {
	t.Helper()
	hook(t, "allow:sign", func() error { return errors.New("not now") })
	tok = a.allowedInvite(room)
	if o, err := b.s.AllowedJoin(context.Background(), "codex-b", tok, 0); err != nil || o.State != JoinStateAccepted {
		t.Fatalf("the join: %+v %v", o, err)
	}
	return tok, func() {
		t.Helper()
		testHook = nil
		a.settle()
		wantNodes(t, "members", a.state(room).Members, a.id, b.id)
	}
}

// The room side signs while the joining machine is away, which comes back
// after the invite and its permission ended: it keeps its outbound
// networking, learns that it was let in, and then stays on.
func TestAllowJoinSignedWhileAwayIsFollowedAfterItsInviteExpired(t *testing.T) {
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

// Once the admin machine says that nobody was let in, networking that only
// that join kept on goes back to off.
func TestAllowNetworkingGoesOffOnceALateJoinIsRefused(t *testing.T) {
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

// A token with the secret of the join in progress but another machine's
// fingerprint is not that invite: nobody is dialled.
func TestAllowResumedJoinNamingAnotherMachineDialsNobody(t *testing.T) {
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

// The preview said ordinary member, and the signed log says admin: the
// joining machine does not hold the room, and the place stays free.
func TestAllowJoinRefusesALogThatGivesMoreThanThePreview(t *testing.T) {
	ctx := context.Background()
	_, _, a, b, room := allowPair(t)
	_, pb := ready(t, a, b, room)
	_, sign := waitingJoin(t, a, b, room)
	sign()
	a.change(room, Change{Kind: core.EntryAdmin, Target: b.id})
	os, err := b.s.j.Resume(ctx, 0)
	if err != nil || len(os) != 1 || os[0].State != JoinStateRefused || os[0].Reason != ReasonGaveMore {
		t.Fatalf("outcome: %+v %v", os, err)
	}
	if _, ok := b.r.rooms[room]; ok {
		t.Fatal("the room is held here")
	}
	if x := b.record(pb.ID); x.Used != 0 || !strings.Contains(x.Refusal, ReasonGaveMore) {
		t.Fatalf("record: %+v", x)
	}
}

// The same when the daemon stopped after it had applied that log and before
// it judged it: the next run drops the room as well.
func TestAllowRoomThatGaveMoreIsDroppedAfterARestartToo(t *testing.T) {
	ctx := context.Background()
	_, _, a, b, room := allowPair(t)
	ready(t, a, b, room)
	_, sign := waitingJoin(t, a, b, room)
	sign()
	a.change(room, Change{Kind: core.EntryAdmin, Target: b.id})
	hook(t, "join:verify", func() error { return errors.New("stopped") })
	if _, err := b.s.j.Resume(ctx, 0); err == nil || b.r.rooms[room] == nil {
		t.Fatalf("not stopped with the log applied: %v", err)
	}
	testHook = nil
	b.again()
	if _, err := b.s.j.Resume(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if b.r.rooms[room] != nil {
		t.Fatal("the room is held here")
	}
}

// The daemon's own polling finished the join between two questions of the
// agent, which used the permission up: the agent is told that it joined.
func TestAllowAgentIsToldOfAJoinThatEndedMeanwhile(t *testing.T) {
	_, _, a, b, room := allowPair(t)
	_, pb := ready(t, a, b, room)
	tok, sign := waitingJoin(t, a, b, room)
	sign()
	if _, err := b.s.j.Resume(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	wantUsed(t, b, pb.ID, 1, store.EndedUsed)
	if o, err := b.allowedJoin(tok); err != nil || o.State != JoinStateSigned || o.Room != room || o.Role != RoleMember {
		t.Fatalf("asked again: %+v %v", o, err)
	}
}

// The admin's person declines: the joining side's record says so, again
// after it was dismissed, and the place stays free.
func TestAllowDeclinedJoinIsInTheRecord(t *testing.T) {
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
	if x := b.record(pb.ID); x.Used != 0 || !x.Shown() || !strings.Contains(x.Refusal, CodeDeclined) {
		t.Fatalf("record: %+v", x)
	}
}

// Networking that one permission turned on stays while a join under
// another has no outcome, after both ended.
func TestAllowNetworkingStaysForAJoinUnderAnotherPermission(t *testing.T) {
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

// The person joined the same room by another invite while a join under a
// permission had no answer yet: of the two, the one that comes late can
// never complete, so it ends, and nothing waits for it.
func TestAllowJoinOvertakenByAnotherOfTheSameRoomEnds(t *testing.T) {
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

// The accept never reached the admin, and the permission ended: asked
// again, the agent's accept is not sent a second time.
func TestAllowLostAcceptIsNotSentAgainAfterTheEnd(t *testing.T) {
	ctx := context.Background()
	clock, _, a, b, room := allowPair(t)
	a.give(AllowAsk{Room: room, Machines: []string{b.id}})
	b.give(AllowAsk{Join: true, Machines: []string{a.id}, Lasts: 5 * time.Minute})
	a.netOn()
	b.netOn()
	tok := a.allowedInvite(room)
	hook(t, "join:accept", func() error { return errors.New("lost") })
	if o, err := b.allowedJoin(tok); err == nil {
		t.Fatalf("the accept was not lost: %+v", o)
	}
	testHook = nil
	*clock = clock.Add(6 * time.Minute) // the invite and a's permission are still good
	_, err := b.allowedJoin(tok)
	wantRefusal(t, "asked again", err, ErrorNotAllowed, store.EndedTime)
	if qs, _ := a.r.Requests(ctx); len(qs) != 0 {
		t.Fatalf("the accept was sent: %+v", qs)
	}
}

// The run that pinned the room was cut off before it knew it held it: the
// join is not over, and the next start completes it.
func TestAllowJoinCutOffAfterItsPinCompletesAtTheNextStart(t *testing.T) {
	ctx := context.Background()
	_, _, a, b, room := allowPair(t)
	_, pb := ready(t, a, b, room)
	_, sign := waitingJoin(t, a, b, room)
	sign()
	hook(t, "join:verify", func() error { return errors.New("cut off") })
	if _, err := b.s.j.Resume(ctx, 0); err == nil {
		t.Fatal("not cut off")
	}
	testHook = nil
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

// The person leaves the room while a join under a permission is under way:
// the agent that asks again is told that it was refused, with the reason,
// not an outcome without a state.
func TestAllowAgentIsToldOfAJoinWhoseRoomWasLeft(t *testing.T) {
	ctx := context.Background()
	_, _, a, b, room := allowPair(t)
	ready(t, a, b, room)
	tok, sign := waitingJoin(t, a, b, room)
	sign() // a signs; b's join is still accepted, its room not yet held
	// b reads the signed log and pins the room, then the run is cut off
	// before it ends the join: the join waits, the room is held here.
	hook(t, "join:verify", func() error { return errors.New("cut off") })
	if _, err := b.s.j.Resume(ctx, 0); err == nil {
		t.Fatal("the run was not cut off")
	}
	testHook = nil
	// The person leaves the room while the join is in progress: the store
	// records the join left, and b's permission to join is not a room
	// permission, so it stays open.
	if err := b.r.Leave(ctx, room); err != nil {
		t.Fatal(err)
	}
	// The agent asks again with the same invite: it is told how the join
	// ended, not an outcome with no state.
	o, err := b.s.AllowedJoin(ctx, "codex-b", tok, 0)
	if err != nil {
		t.Fatalf("the join asked again: %v", err)
	}
	if o.State != JoinStateRefused {
		t.Fatalf("the join asked again after its room was left: state %q reason %q, want %s",
			o.State, o.Reason, JoinStateRefused)
	}
}
