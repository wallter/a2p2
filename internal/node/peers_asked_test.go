package node

import (
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

func TestPeersAreAskedForWhenAnAddressIsMissingOrHourlyAndListedOnlyWhenAsked(t *testing.T) {
	t.Parallel()
	clock := lclock()
	net := newMemNet()
	a := newPNode(t, net, "a", newLNode(t, "a", clock))
	b := newPNode(t, net, "b", newLNode(t, "b", clock))
	c := newPNode(t, net, "c", newLNode(t, "c", clock))
	for _, p := range []*pnode{a, b, c} {
		p.opts.Book = addrbook.NewBook()
		addr := p.name + ".example:7443"
		p.opts.Addrs = func() []string { return []string{addr} }
		p.attach()
	}
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee", History: true})
	for _, p := range []*pnode{b, c} {
		p.pin(room, a.lnode)
		p.pull(room, a.lnode)
		p.mustPull(room, a, PullOpts{})
	}
	var listed []bool
	net.tamper = func(from, _ string, resp *wire.PullResponse) {
		if from == b.id {
			listed = append(listed, resp.Peers != nil)
		}
	}
	asked := func() []bool {
		net.mu.Lock()
		defer net.mu.Unlock()
		var out []bool
		for _, q := range net.heard {
			if q.Sum != "" {
				out = append(out, q.Peers)
			}
		}
		return out
	}
	b.opts.Book.Keep(func(n string) bool { return n == a.id })
	mark, listed := len(asked()), []bool(nil)
	b.mustPull(room, a, PullOpts{})
	if got := b.opts.Book.Addrs(c.id); len(got) != 1 || got[0] != "c.example:7443" {
		t.Fatalf("b learned c at %v", got)
	}
	if q := asked()[mark:]; len(q) == 0 || !q[0] || len(listed) == 0 || !listed[0] {
		t.Fatalf("missing c: asked %v, listed %v", q, listed)
	}
	mark, listed = len(asked()), nil
	b.mustPull(room, a, PullOpts{})
	if q := asked()[mark:]; len(q) == 0 || q[0] || slices.Contains(listed, true) {
		t.Fatalf("with every address: asked %v, listed %v", q, listed)
	}
	*clock = clock.Add(askPeersEvery + time.Minute)
	mark = len(asked())
	b.mustPull(room, a, PullOpts{})
	if q := asked()[mark:]; len(q) == 0 || !q[0] {
		t.Fatalf("an hour later: asked %v", q)
	}
}
