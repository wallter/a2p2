package peer

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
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

func TestOverTLSAPeerWhoseOnlyAddressTheRuleRefusesGetsTheRefusalNotATransportFailure(t *testing.T) {
	ctx := context.Background()
	a, b := newPM(t, "alice", true), newPM(t, "bob", false)
	room := group(t, a, b)
	other := newID(t).NodeID()
	st, err := store.Open(t.TempDir() + "/a2p2.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SetPeerAddrs(ctx, other, []store.PeerAddr{{Node: other, Addr: "127.0.0.1:9", Source: store.AddrPeer, Seen: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	book, err := node.LoadAddrBook(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	cl := NewPullClient(b.id, book)
	t.Cleanup(cl.Close)
	_, err = cl.Pull(ctx, other, &node.PullRequest{V: node.PullVersion, Room: room})
	if !errors.Is(err, node.ErrAddrRefused) || node.TransportFailure(err) {
		t.Fatalf("%v (transport %v)", err, node.TransportFailure(err))
	}
}

func TestOverTLSADeadAddressIsATransportFailure(t *testing.T) {
	set(t, &pullTLSTimeout, 300*time.Millisecond)
	a, b := newPM(t, "alice", true), newPM(t, "bob", false)
	room := group(t, a, b)
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := closed.Addr().String()
	closed.Close()
	other := newID(t).NodeID()
	b.book.Replace(other, []string{addr}, time.Now())
	_, err = b.cl.Pull(context.Background(), other, &node.PullRequest{V: node.PullVersion, Room: room})
	if err == nil || !node.TransportFailure(err) {
		t.Fatalf("%v", err)
	}
}

func TestAClientRetiredByResetPeersIsStillClosedByCloseAndTheListIsBounded(t *testing.T) {
	a, b := newPM(t, "alice", true), newPM(t, "bob", false)
	room := group(t, a, b)
	b.mustPull(room, a, node.PullOpts{})
	b.cl.ResetPeers()
	if len(b.cl.retired) != 1 {
		t.Fatalf("%d retired clients", len(b.cl.retired))
	}
	b.cl.Close()
	if len(b.cl.retired) != 0 {
		t.Fatal("Close left a retired client for the garbage collector to find")
	}
	for range maxRetired + 10 {
		b.cl.client(a.node())
		b.cl.ResetPeers()
	}
	if len(b.cl.retired) > maxRetired {
		t.Fatalf("%d retired clients kept", len(b.cl.retired))
	}
}
