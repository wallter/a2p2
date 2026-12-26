package node

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func restoredAdmin(t *testing.T) (a, b *pnode, net *memNet, room string, q store.Request) {
	t.Helper()
	clock := lclock()
	net = newMemNet()
	a = newPNode(t, net, "a", newLNode(t, "a", clock))
	b = newPNode(t, net, "b", newLNode(t, "b", clock))
	c := newPNode(t, net, "c", newLNode(t, "c", clock))
	room = a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	b.pin(room, a.lnode)
	b.pull(room, a.lnode)
	old := snapshot(t, a)
	a.mustPull(room, b, PullOpts{})
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee", History: true})
	b.mustPull(room, a, PullOpts{})
	restoreFrom(t, a, old)
	q = a.propose(room, Change{Kind: core.EntryAdd, Target: junkNode(1), Name: "j", History: true})
	return a, b, net, room, q
}

func notCaughtUp(err error) bool { return errors.Is(err, ErrNotCaughtUp) }

func TestAnExchangeWhoseAdvertisedHeadsAreNotAcceptedDoesNotUnlockSigning(t *testing.T) {
	t.Parallel()
	a, b, net, room, q := restoredAdmin(t)
	net.tamper = func(_, _ string, resp *wire.PullResponse) { resp.Log.Entries, resp.Log.More = nil, false }
	if _, err := a.pullFrom(room, b, PullOpts{}); err != nil {
		t.Fatalf("the withheld exchange: %v", err)
	}
	signs := a.r.signs
	if _, err := a.r.Confirm(context.Background(), q.ID, true, ConfirmOpts{}); !notCaughtUp(err) || a.r.signs != signs {
		t.Fatalf("after an exchange that withheld the log: %v, signed %d", err, a.r.signs-signs)
	}
	net.tamper = nil
	a.mustPull(room, b, PullOpts{})
	if cf := a.confirm(q.ID); cf.State != store.RequestApproved {
		t.Fatalf("after catching up: %+v", cf)
	}
}

func TestReceiveAloneNeverUnlocksSigning(t *testing.T) {
	t.Parallel()
	a, b, _, room, q := restoredAdmin(t)
	ws, err := b.r.Offer(room)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.r.Receive(context.Background(), room, 0, ws...); err != nil {
		t.Fatal(err)
	}
	if _, err := a.r.Confirm(context.Background(), q.ID, true, ConfirmOpts{}); !notCaughtUp(err) {
		t.Fatalf("after Receive: %v", err)
	}
}

func TestAJoinUnlocksSigningOnlyWhenItCompletes(t *testing.T) {
	t.Parallel()
	clock := lclock()
	jn := newJoinNet()
	a := newLNode(t, "a", clock)
	b := newLNode(t, "b", clock)
	other := newLNode(t, "o", clock)
	jn.serve(a)
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: other.id, Name: "oh", History: true})
	j := b.joiner(jn)
	tok := a.invite(room, RoleAdmin, true)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	for _, q := range a.requests(room) {
		a.confirm(q.ID)
	}
	if rl := b.r.rooms[room]; rl != nil && rl.pulled {
		t.Fatal("caught up before the join completed")
	}
	os, err := j.Resume(context.Background(), time.Minute)
	if err != nil || len(os) != 1 || os[0].State != wire.JoinStateSigned {
		t.Fatalf("resume: %+v %v", os, err)
	}
	if !b.r.rooms[room].pulled {
		t.Fatal("a completed join did not count as caught up")
	}
}

func TestConfirmBeforeCatchingUpNeedsTheExplicitOverrideAndRecordsIt(t *testing.T) {
	t.Parallel()
	a, _, _, room, q := restoredAdmin(t)
	ctx := context.Background()
	if _, err := a.r.Confirm(ctx, q.ID, true, ConfirmOpts{}); !notCaughtUp(err) {
		t.Fatalf("without the override: %v", err)
	}
	if got, _ := a.st.GetRequest(ctx, q.ID); got.State != store.RequestPending {
		t.Fatalf("the refused request is %s, want pending", got.State)
	}
	cf, err := a.r.Confirm(ctx, q.ID, true, ConfirmOpts{NotCaughtUpOK: true})
	if err != nil || cf.State != store.RequestApproved {
		t.Fatalf("with the override: %+v %v", cf, err)
	}
	got, err := a.st.GetRequest(ctx, q.ID)
	if err != nil || !got.NotCaughtUp {
		t.Fatalf("the override was not recorded: %+v %v", got, err)
	}
	_ = room
}

func TestAMemberJoinsAgainThoughTheAdminHasNotCaughtUp(t *testing.T) {
	t.Parallel()
	clock := lclock()
	jn := newJoinNet()
	a := newLNode(t, "a", clock)
	b := newLNode(t, "b", clock)
	other := newLNode(t, "o", clock)
	jn.serve(a)
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: other.id, Name: "oh", History: true})
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	a.restart()
	j := b.joiner(jn)
	tok := a.invite(room, RoleMember, true)
	b.preview(j, tok)
	if o := b.accept(j, tok, 0); o.State != wire.JoinStateSigned {
		t.Fatalf("outcome: %+v", o)
	}
}

func TestARestartedMachineAheadOfItsPeerIsCaughtUpAfterOnePull(t *testing.T) {
	t.Parallel()
	clock := lclock()
	net := newMemNet()
	a := newPNode(t, net, "a", newLNode(t, "a", clock))
	b := newPNode(t, net, "b", newLNode(t, "b", clock))
	d := newPNode(t, net, "d", newLNode(t, "d", clock))
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	a.change(room, Change{Kind: core.EntryAdd, Target: d.id, Name: "dee", History: true})
	b.pin(room, a.lnode)
	b.pull(room, a.lnode)
	d.pin(room, a.lnode)
	d.pull(room, a.lnode)
	a.change(room, Change{Kind: core.EntryAdd, Target: junkNode(7), Name: "later", History: true})
	b.mustPull(room, a, PullOpts{})
	b.restartP()
	if b.pulled(room) {
		t.Fatal("caught up straight after a restart: the test shows nothing")
	}
	b.mustPull(room, d, PullOpts{})
	if st := d.state(room); !slices.Contains(st.Members, junkNode(7)) {
		t.Fatal("the exchange did not give d the entry it lacked")
	}
	if !b.pulled(room) {
		t.Fatal("a machine ahead of its peer was not caught up after pulling from it")
	}
}

func TestACutExchangeStillCountsAsCaughtUp(t *testing.T) {
	t.Parallel()
	clock := lclock()
	net := newMemNet()
	a := newPNode(t, net, "a", newLNode(t, "a", clock))
	b := newPNode(t, net, "b", newLNode(t, "b", clock))
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	b.pin(room, a.lnode)
	b.pull(room, a.lnode)
	a.register("boss")
	a.send(room, "boss", "hello")

	b.restartP()
	if b.pulled(room) {
		t.Fatal("caught up straight after a restart: the test shows nothing")
	}
	b.x.maxRequests = 1
	st := b.mustPull(room, a, PullOpts{})
	if !st.Capped {
		t.Fatalf("the exchange was not cut by the request cap: %+v", st)
	}

	if !b.pulled(room) {
		t.Fatal("a cut exchange whose peer's heads are all held did not count as caught up")
	}
}
