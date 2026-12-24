package node

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func restartedHub(t *testing.T) (h, l1, l2 *pnode, net *memNet, room string, q store.Request) {
	t.Helper()
	clock := lclock()
	net = newMemNet()
	h = newPNode(t, net, "hub", newLNode(t, "hub", clock))
	l1 = newPNode(t, net, "l1", newLNode(t, "l1", clock))
	l2 = newPNode(t, net, "l2", newLNode(t, "l2", clock))
	net.noInbound[l1.id], net.noInbound[l2.id] = true, true
	room = h.create("team")
	h.change(room, Change{Kind: core.EntryAdd, Target: l1.id, Name: "l1", History: true})
	h.change(room, Change{Kind: core.EntryAdd, Target: l2.id, Name: "l2", History: true})
	for _, l := range []*pnode{l1, l2} {
		l.pin(room, h.lnode)
		l.mustPull(room, h, PullOpts{})
	}
	h.restartP()
	if h.pulled(room) {
		t.Fatal("caught up straight after a restart: the test shows nothing")
	}

	for _, l := range []*pnode{l1, l2} {
		if _, err := h.pullFrom(room, l, PullOpts{}); !errors.Is(err, errUnreachable) {
			t.Fatalf("the hub pulled from %s: %v, want unreachable", l.name, err)
		}
	}
	q = h.propose(room, Change{Kind: core.EntryAdd, Target: junkNode(1), Name: "j", History: true})
	return h, l1, l2, net, room, q
}

func confirmRefused(t *testing.T, n *pnode, id, when string) {
	t.Helper()
	signs := n.r.signs
	if _, err := n.r.Confirm(context.Background(), id, true, ConfirmOpts{}); !notCaughtUp(err) || n.r.signs != signs {
		t.Fatalf("%s: %v, signed %d, want not_caught_up", when, err, n.r.signs-signs)
	}
	if n.pulled(n.roomOf(id)) {
		t.Fatalf("%s: the room counts as caught up", when)
	}
}

func flipSig(t *testing.T, w json.RawMessage) json.RawMessage {
	t.Helper()
	var e struct {
		H string `json:"h"`
		S string `json:"s"`
	}
	if err := json.Unmarshal(w, &e); err != nil {
		t.Fatal(err)
	}
	sig, err := base64.StdEncoding.DecodeString(e.S)
	if err != nil {
		t.Fatal(err)
	}
	sig[len(sig)/2] ^= 1
	e.S = base64.StdEncoding.EncodeToString(sig)
	out, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := core.ParseEntry(out); err != nil {
		t.Fatalf("the changed entry does not parse: %v", err)
	}
	return out
}

func (p *pnode) roomOf(id string) string {
	p.t.Helper()
	q, err := p.st.GetRequest(context.Background(), id)
	if err != nil {
		p.t.Fatal(err)
	}
	return q.Room
}

func TestARestartedHubWhoseMembersOnlyDialOutCanApproveAfterAMemberPullsFromIt(t *testing.T) {
	t.Parallel()
	h, l1, _, _, room, q := restartedHub(t)
	confirmRefused(t, h, q.ID, "before any member pulled")
	l1.mustPull(room, h, PullOpts{})
	if !h.pulled(room) {
		t.Fatal("a pull from a member whose every head is held here did not count as caught up")
	}
	if cf := h.confirm(q.ID); cf.State != store.RequestApproved {
		t.Fatalf("after a member pulled: %+v", cf)
	}
	if got, err := h.st.GetRequest(context.Background(), q.ID); err != nil || got.NotCaughtUp {
		t.Fatalf("approved with the override recorded: %+v %v", got, err)
	}
}

func TestBeforeAnyMemberPullsARestartedHubStillNeedsTheOverride(t *testing.T) {
	t.Parallel()
	h, _, _, _, room, q := restartedHub(t)
	confirmRefused(t, h, q.ID, "with no member pulled")
	cf, err := h.r.Confirm(context.Background(), q.ID, true, ConfirmOpts{NotCaughtUpOK: true})
	if err != nil || cf.State != store.RequestApproved {
		t.Fatalf("with the override: %+v %v", cf, err)
	}
	if got, err := h.st.GetRequest(context.Background(), q.ID); err != nil || !got.NotCaughtUp {
		t.Fatalf("the override was not recorded: %+v %v", got, err)
	}
	if h.pulled(room) {
		t.Fatal("signing with the override counted as caught up")
	}
}

func TestAPullThatAdvertisesHeadsItDoesNotHandOverDoesNotUnlockSigning(t *testing.T) {
	t.Parallel()
	a, b, net, room, q := restoredAdmin(t)
	carried := 0

	withheld := func(_, to string, r *wire.PullRequest) {
		if to == a.id {
			carried += len(r.Log.Entries)
			r.Log.Entries = nil
		}
	}
	badSig := func(_, to string, r *wire.PullRequest) {
		if to == a.id {
			carried += len(r.Log.Entries)
			for i, w := range r.Log.Entries {
				r.Log.Entries[i] = flipSig(t, w)
			}
		}
	}
	madeUp := func(_, to string, r *wire.PullRequest) {
		if to == a.id {
			r.Log.Heads, r.Log.Entries = []string{strings.Repeat("ab", 32)}, nil
		}
	}

	oneHeld := func(_, to string, r *wire.PullRequest) {
		if to == a.id {
			r.Log.Heads, r.Log.Entries = []string{a.r.rooms[room].createID, strings.Repeat("cd", 32)}, nil
		}
	}
	for _, c := range []struct {
		name   string
		tamper func(from, to string, q *wire.PullRequest)
	}{{"entries withheld", withheld}, {"entries refused", badSig}, {"heads made up", madeUp}, {"one head of two held", oneHeld}} {
		net.tamperReq, carried = c.tamper, 0
		_, _ = b.pullFrom(room, a, PullOpts{})
		if c.name == "entries refused" && carried == 0 {
			t.Fatal("no entries to refuse: the case shows nothing")
		}
		confirmRefused(t, a, q.ID, "after a pull with "+c.name)
	}
	net.tamperReq = nil
	b.mustPull(room, a, PullOpts{})
	if !a.pulled(room) {
		t.Fatal("the pull that handed over the entries did not count as caught up")
	}
	if cf := a.confirm(q.ID); cf.State != store.RequestApproved {
		t.Fatalf("after catching up: %+v", cf)
	}
}

func TestAPullFromANonMemberOrARefusedPullDoesNotUnlockSigning(t *testing.T) {
	t.Parallel()
	h, l1, l2, net, room, q := restartedHub(t)

	x := newPNode(t, net, "x", newLNode(t, "x", lclock()))
	x.pin(room, h.lnode)
	if _, err := x.pullFrom(room, h, PullOpts{}); !isNotMember(err) {
		t.Fatalf("a stranger's pull: %v, want not_member", err)
	}
	confirmRefused(t, h, q.ID, "after a stranger's pull")

	rm := h.propose(room, Change{Kind: core.EntryRemove, Target: l2.id, Name: "l2"})
	if cf, err := h.r.Confirm(context.Background(), rm.ID, true, ConfirmOpts{NotCaughtUpOK: true}); err != nil || cf.State != store.RequestApproved {
		t.Fatalf("the removal: %+v %v", cf, err)
	}
	if _, err := l2.pullFrom(room, h, PullOpts{}); !isNotMember(err) {
		t.Fatalf("a removed member's pull: %v, want not_member", err)
	}
	confirmRefused(t, h, q.ID, "after a removed member's pull")

	net.tamperReq = func(_, _ string, r *wire.PullRequest) { r.V = 0 }
	if _, err := l1.pullFrom(room, h, PullOpts{}); err == nil {
		t.Fatal("the malformed request was served")
	}
	confirmRefused(t, h, q.ID, "after a refused pull")
	net.tamperReq = nil

	l3 := newPNode(t, net, "l3", newLNode(t, "l3", lclock()))
	net.noInbound[l3.id] = true
	add := h.propose(room, Change{Kind: core.EntryAdd, Target: l3.id, Name: "l3", History: true})
	if cf, err := h.r.Confirm(context.Background(), add.ID, true, ConfirmOpts{NotCaughtUpOK: true}); err != nil || cf.State != store.RequestApproved {
		t.Fatalf("adding l3: %+v %v", cf, err)
	}
	l3.pin(room, h.lnode)

	h.x.atRelease = func(_, p string, _ *wire.PullRequest) {
		if p != l1.id {
			return
		}
		h.x.atRelease = nil
		rm := h.propose(room, Change{Kind: core.EntryRemove, Target: l1.id, Name: "l1"})
		if cf, err := h.r.Confirm(context.Background(), rm.ID, true, ConfirmOpts{NotCaughtUpOK: true}); err != nil || cf.State != store.RequestApproved {
			t.Errorf("removing l1: %+v %v", cf, err)
		}
	}
	if _, err := l1.pullFrom(room, h, PullOpts{}); !isNotMember(err) {
		t.Fatalf("a pull whose member was removed before release: %v, want not_member", err)
	}
	confirmRefused(t, h, q.ID, "after a pull refused at release")
	l3.mustPull(room, h, PullOpts{})
	if cf := h.confirm(q.ID); cf.State != store.RequestApproved {
		t.Fatalf("after a member pulled: %+v", cf)
	}
}

func TestAHeadListCutAtTheLimitDoesNotUnlockSigning(t *testing.T) {
	t.Parallel()
	h, l1, _, _, room, _ := restartedHub(t)
	ctx := context.Background()
	for i := range wire.MaxLogHeads {
		q, err := proposeAnyKnown(h.r, ctx, room, Change{Kind: core.EntryAdd, Target: junkNode(100 + i), Name: "j", History: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.r.Confirm(ctx, q.ID, true, ConfirmOpts{NotCaughtUpOK: true}); err != nil {
			t.Fatal(err)
		}
	}
	var held []string
	h.r.mu.Lock()
	for id, row := range h.r.rooms[room].state {
		if row.State == store.LogAccepted {
			held = append(held, id)
		}
	}
	h.r.mu.Unlock()
	if len(held) < wire.MaxLogHeads {
		t.Fatalf("only %d entries held", len(held))
	}
	h.r.caughtUp(room, l1.id, 0, held[:wire.MaxLogHeads])
	if h.pulled(room) {
		t.Fatal("a list of MaxLogHeads held heads counted as caught up")
	}
	h.r.caughtUp(room, l1.id, 0, held[:wire.MaxLogHeads-1])
	if !h.pulled(room) {
		t.Fatal("a shorter list of held heads did not count as caught up")
	}
}
