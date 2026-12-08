package node

import (
	"fmt"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

// An offer built from a stale summary gives the peer records it already
// holds, here its own: they are placed as held without a second full
// signature check (D85). A copy with a changed signature is still checked
// and refused (core, TestARecordWithAChangedSignatureIsRefusedAfterItsGoodCopyVerified).
// Counts, not time.
// Requirements: PROTOCOL section 2 G1, D85
func TestRecordsOfferedBackToTheirAuthorAreNotCheckedInFullAgain(t *testing.T) {
	clock := lclock()
	net := newMemNet()
	a := newPNode(t, net, "a", newLNode(t, "a", clock))
	b := newPNode(t, net, "b", newLNode(t, "b", clock))
	c := newPNode(t, net, "c", newLNode(t, "c", clock))
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee", History: true})
	b.pin(room, a.lnode)
	c.pin(room, a.lnode)
	a.register("alice")
	b.mustPull(room, a, PullOpts{})
	c.mustPull(room, a, PullOpts{})
	const n = 20
	for i := range n {
		a.send(room, "alice", fmt.Sprint("m", i))
	}
	b.mustPull(room, a, PullOpts{})
	if st := c.mustPull(room, b, PullOpts{}); st.Stored != n {
		t.Fatalf("c from b: %+v", st)
	}
	c0, r0 := core.VerifyCounts()
	st := c.mustPull(room, a, PullOpts{Offer: true})
	c1, r1 := core.VerifyCounts()
	if st.Offered != n {
		t.Fatalf("c should offer a its own %d records on a stale summary: %+v", n, st)
	}
	// Without the memo a checks each of the n in full. The counters are
	// the process's, so a stray goroutine of an earlier test could add a
	// check; it could not add n/2.
	if c1-c0 >= n/2 || r1-r0 < n {
		t.Fatalf("the offer back cost %d full checks and %d remembered, want none and at least %d", c1-c0, r1-r0, n)
	}
}
