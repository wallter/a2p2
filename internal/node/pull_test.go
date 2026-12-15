package node

import (
	"context"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// pnode is an lnode with the pull exchange over a shared memNet.
type pnode struct {
	*lnode
	x    *Exchange
	net  *memNet
	opts ExchangeOpts
}

func newPNode(t *testing.T, net *memNet, name string, l *lnode) *pnode {
	p := &pnode{lnode: l, net: net}
	p.attach()
	return p
}

func (p *pnode) attach() {
	p.x = NewExchange(p.r, p.net.link(p.id), p.opts)
	p.net.attach(p.id, p.x)
}

func (p *pnode) restartP() {
	p.restart()
	p.attach()
}

func (p *pnode) pullFrom(room string, s *pnode, o PullOpts) (PullStats, error) {
	return p.x.Pull(context.Background(), room, s.id, o)
}

func (p *pnode) mustPull(room string, s *pnode, o PullOpts) PullStats {
	p.t.Helper()
	st, err := p.pullFrom(room, s, o)
	if err != nil {
		p.t.Fatalf("%s pulls from %s: %v", p.name, s.name, err)
	}
	return st
}

func TestPullSmoke(t *testing.T) {
	clock := lclock()
	net := newMemNet()
	a := newPNode(t, net, "a", newLNode(t, "a", clock))
	b := newPNode(t, net, "b", newLNode(t, "b", clock))
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	b.pin(room, a.lnode)
	a.register("alice")
	b.register("bob")
	a.send(room, "alice", "hello")
	st := b.mustPull(room, a, PullOpts{})
	t.Logf("%+v", st)
	if es := b.inbox(room, "bob"); len(es) != 1 || es[0].Text != "hello" {
		t.Fatalf("bob: %+v", es)
	}
	b.send(room, "bob", "back")
	st = b.mustPull(room, a, PullOpts{Offer: true})
	t.Logf("%+v", st)
	if es := a.inbox(room, "alice"); len(es) != 1 || es[0].Text != "back" {
		t.Fatalf("alice: %+v", es)
	}
	st = b.mustPull(room, a, PullOpts{})
	t.Logf("%+v", st)
}

// Both sides persist peer observations on an idle pull. Waiting readers
// can reuse an empty inbox until a record, membership or gap changes.
func TestIdlePullKeepsEmptyInboxesCurrent(t *testing.T) {
	a, b, _, room, ac, bc := pairWithClocks(t)
	a.send(room, "alice", "hello")
	b.mustPull(room, a, PullOpts{})
	b.mustPull(room, a, PullOpts{})
	versions := func() [2]int64 { return [2]int64{a.st.InboxChanges(), b.st.InboxChanges()} }
	before := versions()
	x, y := a.st.Changes(), b.st.Changes()
	for range 10 {
		*ac, *bc = ac.Add(time.Second), bc.Add(time.Second)
		b.mustPull(room, a, PullOpts{})
	}
	if a.st.Changes() == x || b.st.Changes() == y {
		t.Fatal("expected peer observation writes on both sides")
	}
	for _, side := range [][2]*pnode{{a, b}, {b, a}} {
		_, rows := observedOf(t, side[0], room, side[1].id)
		if len(rows) == 0 || !rows[0].At.Equal(*side[0].clock) {
			t.Fatalf("%s did not refresh its report: %+v", side[0].name, rows)
		}
	}
	if after := versions(); after != before {
		t.Fatalf("10 idle pulls changed inbox versions from %v to %v", before, after)
	}
	a.send(room, "alice", "new")
	b.mustPull(room, a, PullOpts{})
	if after := versions(); after[0] == before[0] || after[1] == before[1] {
		t.Fatalf("new mail did not invalidate both inboxes: %v -> %v", before, after)
	}
}
