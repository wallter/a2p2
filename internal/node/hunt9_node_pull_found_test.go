package node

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
	b.pull(room, a.lnode)
	a.register("boss")
	a.send(room, "boss", "hello")

	b.restartP()
	if b.pulled(room) {
		t.Fatal("caught up straight after a restart: the test shows nothing")
	}
	defer func(v int) { pullMaxRequests = v }(pullMaxRequests)
	pullMaxRequests = 1
	st := b.mustPull(room, a, PullOpts{})
	if !st.Capped {
		t.Fatalf("the exchange was not cut by the request cap: %+v", st)
	}

	if !b.pulled(room) {
		t.Fatal("a cut exchange whose peer's heads are all held did not count as caught up")
	}
}
