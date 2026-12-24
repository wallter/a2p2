package node

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
)

func requested(log []sent, from string) map[string]bool {
	out := map[string]bool{}
	for _, s := range log {
		if s.from == from {
			out[s.to] = true
		}
	}
	return out
}

func TestTheRotatingAnchorSkipsMembersWithNoAddressAndTakesOneThatGainsOne(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a := newSNode(t, "a", net)
		b, c, d := newSNode(t, "b", net), newSNode(t, "c", net), newSNode(t, "d", net)
		sgroup(t, a, b, c, d)
		a.x.book = addrbook.NewBook()
		a.x.book.Learn(b.id, []string{"b.test:7443"}, net.clock.Now())
		schedule(t, net, a)
		net.run(t, 10*time.Minute)
		got := requested(net.sent(), a.id)
		if !got[b.id] || got[c.id] || got[d.id] {
			t.Fatalf("with an address for b only, a asked %v", got)
		}

		a.x.book.Learn(c.id, []string{"c.test:7443"}, net.clock.Now())
		net.run(t, 5*time.Minute)
		got = requested(net.sent(), a.id)
		if !got[c.id] || got[d.id] {
			t.Fatalf("after c gained an address, a asked %v", got)
		}
	})

	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b, c := newSNode(t, "a", net), newSNode(t, "b", net), newSNode(t, "c", net)
		sgroup(t, a, b, c)
		a.x.book = addrbook.NewBook()
		schedule(t, net, a)
		net.run(t, 10*time.Minute)
		got := requested(net.sent(), a.id)
		if !slices.Equal([]bool{got[b.id], got[c.id]}, []bool{true, true}) {
			t.Fatalf("with no address held, a asked %v", got)
		}
	})
}
