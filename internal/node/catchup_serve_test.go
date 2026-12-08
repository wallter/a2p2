package node

// The serving half of "caught up" (DESIGN section 3): a machine that
// serves a pull request from a current member, identified by its
// connection, whose every advertised log head is accepted here once the
// request's entries are applied, has caught up with that member's log.
// Without it a restarted hub, which can dial nobody when every other
// member connects out only, refused every approval for the rest of its
// run.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// restartedHub is a star on memnet, as newStar lays it out: the hub h
// takes connections, the laptops l1 and l2 connect out only. Both
// laptops hold the room's log; then h restarts and its person proposes
// a change, q.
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
	// The hub cannot catch up by pulling: no laptop takes a connection.
	for _, l := range []*pnode{l1, l2} {
		if _, err := h.pullFrom(room, l, PullOpts{}); !errors.Is(err, errUnreachable) {
			t.Fatalf("the hub pulled from %s: %v, want unreachable", l.name, err)
		}
	}
	q = h.propose(room, Change{Kind: core.EntryAdd, Target: junkNode(1), Name: "j", History: true})
	return h, l1, l2, net, room, q
}

// confirmRefused fails unless n's Confirm of id refuses with
// not_caught_up and signs nothing.
func confirmRefused(t *testing.T, n *pnode, id, when string) {
	t.Helper()
	signs := n.r.signs
	if _, err := n.r.Confirm(context.Background(), id, true); !notCaughtUp(err) || n.r.signs != signs {
		t.Fatalf("%s: %v, signed %d, want not_caught_up", when, err, n.r.signs-signs)
	}
	if n.pulled(n.roomOf(id)) {
		t.Fatalf("%s: the room counts as caught up", when)
	}
}

func (p *pnode) roomOf(id string) string {
	p.t.Helper()
	q, err := p.st.GetRequest(context.Background(), id)
	if err != nil {
		p.t.Fatal(err)
	}
	return q.Room
}

// A restarted hub that nobody can dial catches up when a member pulls
// from it, and approves without the override.
//
// Requirements: T9
func TestARestartedHubWhoseMembersOnlyDialOutCanApproveAfterAMemberPullsFromIt(t *testing.T) {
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

// Before any member pulls from it, a restarted hub that cannot dial
// anyone still needs the explicit override, which is recorded.
//
// Requirements: T9
func TestBeforeAnyMemberPullsARestartedHubStillNeedsTheOverride(t *testing.T) {
	h, _, _, _, room, q := restartedHub(t)
	confirmRefused(t, h, q.ID, "with no member pulled")
	cf, err := h.r.ConfirmWith(context.Background(), q.ID, true, ConfirmOpts{NotCaughtUpOK: true})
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

// A member's pull request that names log heads it does not hand over, or
// whose entries are refused, or that names heads nobody holds, unlocks
// nothing on a restored admin that lacks them; the pull that hands them
// over does.
//
// Requirements: T9
func TestAPullThatAdvertisesHeadsItDoesNotHandOverDoesNotUnlockSigning(t *testing.T) {
	a, b, net, room, q := restoredAdmin(t)
	carried := 0 // entries the tampered requests carried
	// b believes a holds the add of c (a held it when b last pulled), so
	// its request names that head and need not carry it.
	withheld := func(_, to string, r *PullRequest) {
		if to == a.id {
			carried += len(r.Log.Entries)
			r.Log.Entries = nil
		}
	}
	garbled := func(_, to string, r *PullRequest) {
		if to == a.id {
			carried += len(r.Log.Entries)
			for i, w := range r.Log.Entries {
				// a valid wire string whose entry does not parse
				r.Log.Entries[i] = json.RawMessage(strings.Replace(string(w), `"`, `"x`, 2))
			}
		}
	}
	madeUp := func(_, to string, r *PullRequest) {
		if to == a.id {
			r.Log.Heads, r.Log.Entries = []string{strings.Repeat("ab", 32)}, nil
		}
	}
	for _, c := range []struct {
		name   string
		tamper func(from, to string, q *PullRequest)
	}{{"entries withheld", withheld}, {"entries refused", garbled}, {"heads made up", madeUp}} {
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

// A pull from a key that is not a member, from a member removed here, or
// a pull refused before it is applied, unlocks nothing, even when every
// head it names is held here; the member's own pull then does.
//
// Requirements: T9
func TestAPullFromANonMemberOrARefusedPullDoesNotUnlockSigning(t *testing.T) {
	h, l1, l2, net, room, q := restartedHub(t)
	// A stranger holding the room's create entry: its one head is held.
	x := newPNode(t, net, "x", newLNode(t, "x", lclock()))
	x.pin(room, h.lnode)
	if _, err := x.pullFrom(room, h, PullOpts{}); !isNotMember(err) {
		t.Fatalf("a stranger's pull: %v, want not_member", err)
	}
	confirmRefused(t, h, q.ID, "after a stranger's pull")
	// l2 removed here (with the override) and not told: every head it
	// names is still held here.
	rm := h.propose(room, Change{Kind: core.EntryRemove, Target: l2.id, Name: "l2"})
	if cf, err := h.r.ConfirmWith(context.Background(), rm.ID, true, ConfirmOpts{NotCaughtUpOK: true}); err != nil || cf.State != store.RequestApproved {
		t.Fatalf("the removal: %+v %v", cf, err)
	}
	if _, err := l2.pullFrom(room, h, PullOpts{}); !isNotMember(err) {
		t.Fatalf("a removed member's pull: %v, want not_member", err)
	}
	confirmRefused(t, h, q.ID, "after a removed member's pull")
	// A member's request refused as malformed is not applied.
	net.tamperReq = func(_, _ string, r *PullRequest) { r.V = 0 }
	if _, err := l1.pullFrom(room, h, PullOpts{}); err == nil {
		t.Fatal("the malformed request was served")
	}
	confirmRefused(t, h, q.ID, "after a refused pull")
	net.tamperReq = nil
	l1.mustPull(room, h, PullOpts{})
	if cf := h.confirm(q.ID); cf.State != store.RequestApproved {
		t.Fatalf("after a member pulled: %+v", cf)
	}
}
