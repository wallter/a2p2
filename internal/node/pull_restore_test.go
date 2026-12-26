package node

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

func TestARestoredServerPagesTheLogFromAMemberThenServesANewPeer(t *testing.T) {
	t.Parallel()
	clock := lclock()
	net := newMemNet()
	a := newPNode(t, net, "a", newLNode(t, "a", clock))
	s := newPNode(t, net, "s", newLNode(t, "s", clock))
	n := newPNode(t, net, "n", newLNode(t, "n", clock))
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: s.id, Name: "ess", History: true})
	s.pin(room, a.lnode)
	s.pull(room, a.lnode)
	for i := 0; i < 140; i++ {
		a.change(room, Change{Kind: core.EntryAdd, Target: junkNode(i), Name: "j", History: true})
		a.change(room, Change{Kind: core.EntryRemove, Target: junkNode(i)})
	}
	a.change(room, Change{Kind: core.EntryAdd, Target: n.id, Name: "en", History: true})
	n.pin(room, a.lnode)
	n.pull(room, a.lnode)

	var entries []int
	for i := 0; i < 4; i++ {
		_, err := n.pullFrom(room, s, PullOpts{})
		if !isNotMember(err) || len(net.heard) != i+1 {
			t.Fatalf("pull %d from the stale server: %v, %d requests in all", i, err, len(net.heard))
		}
		entries = append(entries, len(net.heard[i].Log.Entries))
	}
	if entries[1] != wire.MaxLogEntries || entries[2] != 0 || entries[3] != 0 {
		t.Fatalf("entries sent: %v", entries)
	}
	l := capture(net)
	s.mustPull(room, a, PullOpts{})
	more := 0
	for _, r := range l.resps {
		if r.Log.More {
			more++
		}
	}
	if more < 1 || !slices.Contains(s.state(room).Members, n.id) {
		t.Fatalf("the server did not page the log: %d cut responses, members %v", more, s.state(room).Members)
	}
	n.mustPull(room, s, PullOpts{})
}

func TestALogBatchIsCutByBytesAndContinued(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	for i := 0; i < 30; i++ {
		a.change(room, Change{Kind: core.EntryAdd, Target: junkNode(i), Name: "j", History: true})
	}
	maxResponseBytes := 64 << 10
	a.x.maxResponseBytes = maxResponseBytes
	b.x.maxResponseBytes = maxResponseBytes
	l := capture(net)
	b.mustPull(room, a, PullOpts{})
	cut := false
	for _, r := range l.resps {
		raw, _ := json.Marshal(r)
		if len(raw) > maxResponseBytes {
			t.Fatalf("response of %d bytes over the limit", len(raw))
		}
		cut = cut || r.Log.More
	}
	ah, _ := a.r.rooms[room].logHeads()
	bh, _ := b.r.rooms[room].logHeads()
	if !cut || !sameSet(ah, bh) {
		t.Fatalf("cut %v, heads %v and %v", cut, ah, bh)
	}
}

func TestAServerRestoredWithFewEntriesMissingIsHealedByOneResend(t *testing.T) {
	t.Parallel()
	clock := lclock()
	net := newMemNet()
	a := newPNode(t, net, "a", newLNode(t, "a", clock))
	s := newPNode(t, net, "s", newLNode(t, "s", clock))
	n := newPNode(t, net, "n", newLNode(t, "n", clock))
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: s.id, Name: "ess", History: true})
	s.pin(room, a.lnode)
	s.pull(room, a.lnode)
	old := snapshot(t, s)
	for i := 0; i < 10; i++ {
		a.change(room, Change{Kind: core.EntryAdd, Target: junkNode(i), Name: "j", History: true})
	}
	a.change(room, Change{Kind: core.EntryAdd, Target: n.id, Name: "en", History: true})
	n.pin(room, a.lnode)
	n.pull(room, a.lnode)
	s.pull(room, a.lnode)
	n.mustPull(room, s, PullOpts{})
	restoreFrom(t, s, old)
	_, err := n.pullFrom(room, s, PullOpts{})
	if !isNotMember(err) {
		t.Fatalf("first attempt: %v", err)
	}
	l := capture(net)
	if _, err := n.pullFrom(room, s, PullOpts{}); err != nil {
		t.Fatalf("the resend: %v", err)
	}
	if len(l.reqs[0].Log.Entries) < 11 {
		t.Fatalf("the resend carried %d entries", len(l.reqs[0].Log.Entries))
	}
}
