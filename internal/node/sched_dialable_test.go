package node

// Which members an anchor may take (sched.go, dialable): those this
// machine holds a way to dial. A member that only connects out has none,
// and dialling it only fails and backs off.

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

// requested is the members from asked at least once in log.
func requested(log []sent, from string) map[string]bool {
	out := map[string]bool{}
	for _, s := range log {
		if s.from == from {
			out[s.to] = true
		}
	}
	return out
}

// The anchors of a machine that holds an address for one member only pull
// that member, and not the two that connect out only, though both answer.
// A member that gains a pinned address, and one that gains a link URL a
// person gave, are taken from the next pick. With no address held for any
// member the choice is as it was.
//
// Requirements: N2, D2
func TestTheRotatingAnchorSkipsMembersWithNoAddressAndTakesOneThatGainsOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a := newSNode(t, "a", net)
		b, c, d := newSNode(t, "b", net), newSNode(t, "c", net), newSNode(t, "d", net)
		sgroup(t, a, b, c, d)
		a.x.book = NewAddrBook()
		a.x.book.Learn(b.id, []string{"b.test:7443"}, net.clock.Now())
		schedule(t, net, a)
		net.run(t, 10*time.Minute)
		got := requested(net.sent(), a.id)
		if !got[b.id] || got[c.id] || got[d.id] {
			t.Fatalf("with an address for b only, a asked %v", got)
		}
		// c gains a pinned address.
		a.x.book.Learn(c.id, []string{"c.test:7443"}, net.clock.Now())
		net.run(t, 5*time.Minute)
		got = requested(net.sent(), a.id)
		if !got[c.id] || got[d.id] {
			t.Fatalf("after c gained an address, a asked %v", got)
		}
		// d gains a link URL a person gave.
		if rej := a.x.book.SetLinkPeers(map[string]string{d.id: linkA}); len(rej) != 0 {
			t.Fatalf("link refused: %v", rej)
		}
		net.run(t, 10*time.Minute)
		if got = requested(net.sent(), a.id); !got[d.id] {
			t.Fatalf("after d gained a link URL, a asked %v", got)
		}
	})
	// A link URL another member only listed is not a way to dial.
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b, c := newSNode(t, "a", net), newSNode(t, "b", net), newSNode(t, "c", net)
		sgroup(t, a, b, c)
		a.x.book = NewAddrBook()
		a.x.book.Learn(b.id, []string{"b.test:7443"}, net.clock.Now())
		a.x.book.Listed(c.id, []string{linkA}, net.clock.Now())
		schedule(t, net, a)
		net.run(t, 10*time.Minute)
		if got := requested(net.sent(), a.id); got[c.id] {
			t.Fatalf("a asked c on a link only another member listed: %v", got)
		}
	})
	// No address for anyone: nothing is left out.
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b, c := newSNode(t, "a", net), newSNode(t, "b", net), newSNode(t, "c", net)
		sgroup(t, a, b, c)
		a.x.book = NewAddrBook()
		schedule(t, net, a)
		net.run(t, 10*time.Minute)
		got := requested(net.sent(), a.id)
		if !slices.Equal([]bool{got[b.id], got[c.id]}, []bool{true, true}) {
			t.Fatalf("with no address held, a asked %v", got)
		}
	})
}
