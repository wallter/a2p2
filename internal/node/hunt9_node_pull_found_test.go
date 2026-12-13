package node

// A hunt test: DESIGN section 3 lets a daemon sign a room's entries only
// once it has caught up with that room's log from another member; the rule
// is "rl.pulled is set by an exchange with a current member in which every
// log head that member advertised is accepted here" (maySign, requests.go).
// Exchange.Pull marks that for an exchange that ends without progress and
// for one cut at pullRoundsPerPull rounds (both call x.pulled), but the
// exchange cut at the request cap (errPullCapped) calls only x.exchanged
// (pull_request.go), so a machine that catches up through a cut exchange --
// behind a message backlog that fills the request cap -- stays not_caught_up
// and cannot sign until a later exchange happens not to be cut.

import (
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

func TestACutExchangeStillCountsAsCaughtUp(t *testing.T) {
	clock := lclock()
	net := newMemNet()
	a := newPNode(t, net, "a", newLNode(t, "a", clock))
	b := newPNode(t, net, "b", newLNode(t, "b", clock))
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	b.pin(room, a.lnode)
	b.pull(room, a.lnode) // b holds the whole log; caught up with a
	a.register("boss")
	a.send(room, "boss", "hello") // a record b does not hold yet, so the
	// summaries differ and the exchange below takes detail
	b.restartP() // not caught up now
	if b.pulled(room) {
		t.Fatal("caught up straight after a restart: the test shows nothing")
	}
	defer func(v int) { pullMaxRequests = v }(pullMaxRequests)
	pullMaxRequests = 1 // the exchange that follows is cut at the request cap
	st := b.mustPull(room, a, PullOpts{})
	if !st.Capped {
		t.Fatalf("the exchange was not cut by the request cap: %+v", st)
	}
	// Every log head a advertised is accepted here (b held the whole log),
	// so this cut exchange counts as caught up as any other exchange does.
	if !b.pulled(room) {
		t.Fatal("a cut exchange whose peer's heads are all held did not count as caught up")
	}
}
