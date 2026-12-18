package peer

import (
	"net"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

func TestOverTLSWithTwoAddressesBlockingTheFirstMovesTheSamePullToTheSecondWithinOneDialAndOneTLSTimeout(t *testing.T) {
	set(t, &pullTLSTimeout, 300*time.Millisecond)
	a, b := newPM(t, "alice", true), newPM(t, "bob", false)
	room := group(t, a, b)
	stall, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stall.Close() })
	go func() {
		for {
			c, err := stall.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { c.Close() })
		}
	}()
	b.book.Replace(a.node(), []string{stall.Addr().String(), a.addr}, time.Now())
	b.book.Worked(a.node(), stall.Addr().String())
	start := time.Now()
	if _, err := b.pull(room, a, node.PullOpts{}); err != nil {
		t.Fatalf("the pull did not move to the second address: %v", err)
	}
	if took, bound := time.Since(start), dialTimeout+pullTLSTimeout; took > bound {
		t.Fatalf("moved to the second address after %v, the bound is %v", took, bound)
	}
	if got := b.book.Addrs(a.node()); got[0] != a.addr {
		t.Fatalf("the address that worked is not first: %v", got)
	}
}

func TestResetPeersDropsTheClientsAndTheNextPullDialsAgain(t *testing.T) {
	a, b := newPM(t, "alice", true), newPM(t, "bob", false)
	room := group(t, a, b)
	b.mustPull(room, a, node.PullOpts{})
	before := b.cl.client(a.node())
	b.cl.ResetPeers()
	if after := b.cl.client(a.node()); after == before {
		t.Fatal("the client with its possibly stale connections was kept")
	}
	b.mustPull(room, a, node.PullOpts{})
}

func TestTheHTTP2PingTimeoutsFitInsideThePullTimeout(t *testing.T) {
	if pullPingSend+pullPingTimeout >= pullTimeout {
		t.Fatalf("a dead connection is noticed after %v, not before the pull times out at %v", pullPingSend+pullPingTimeout, pullTimeout)
	}
}
