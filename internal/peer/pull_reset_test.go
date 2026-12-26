package peer

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func TestOverTLSWithTwoAddressesBlockingTheFirstMovesTheSamePullToTheSecondWithinOneDialAndOneTLSTimeout(t *testing.T) {
	a, b := newPM(t, "alice", true), newPM(t, "bob", false)
	room := group(t, a, b)
	set(t, &pullTLSTimeout, time.Second)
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
	t.Parallel()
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
	t.Parallel()
	if pullPingSend+pullPingTimeout >= pullTimeout {
		t.Fatalf("a dead connection is noticed after %v, not before the pull times out at %v", pullPingSend+pullPingTimeout, pullTimeout)
	}
}

func TestOverTLSAPeerWhoseOnlyAddressTheRuleRefusesGetsTheRefusalNotATransportFailure(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b := newPM(t, "alice", true), newPM(t, "bob", false)
	room := group(t, a, b)
	other := newID(t).NodeID()
	st, err := store.OpenTest(t.TempDir() + "/a2p2.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SetPeerAddrs(ctx, other, []store.PeerAddr{{Node: other, Addr: "127.0.0.1:9", Source: store.AddrPeer, Seen: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	book, err := addrbook.LoadBook(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	cl := NewPullClient(b.id, book)
	t.Cleanup(cl.Close)
	_, err = cl.Pull(ctx, other, &wire.PullRequest{V: wire.PullVersion, Room: room})
	if !errors.Is(err, wire.ErrAddrRefused) || node.TransportFailure(err) {
		t.Fatalf("%v (transport %v)", err, node.TransportFailure(err))
	}
}

func TestOverTLSADeadAddressIsATransportFailure(t *testing.T) {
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
	_, err = b.cl.Pull(context.Background(), other, &wire.PullRequest{V: wire.PullVersion, Room: room})
	if err == nil || !node.TransportFailure(err) {
		t.Fatalf("%v", err)
	}
}

func closeWatchingProxy(t *testing.T, to string) (addr string, closed <-chan struct{}) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	gone := make(chan struct{}, 8)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			d, err := net.Dial("tcp", to)
			if err != nil {
				c.Close()
				continue
			}
			t.Cleanup(func() { c.Close(); d.Close() })
			go io.Copy(c, d)
			go func() {
				io.Copy(d, c)
				d.Close()
				gone <- struct{}{}
			}()
		}
	}()
	return ln.Addr().String(), gone
}

func TestAConnectionOfAClientRetiredWhileItsPullWasInFlightIsClosedWhenThePullReturns(t *testing.T) {
	t.Parallel()
	a, b := newPM(t, "alice", true), newPM(t, "bob", false)
	room := group(t, a, b)
	proxy, closed := closeWatchingProxy(t, a.addr)
	b.book.Replace(a.node(), []string{proxy}, time.Now())
	b.book.Worked(a.node(), proxy)
	done := make(chan error, 1)
	go func() {
		_, err := b.pull(room, a, node.PullOpts{WaitMS: 1500})
		done <- err
	}()
	time.Sleep(400 * time.Millisecond)
	b.cl.ResetPeers()
	select {
	case <-closed:
		t.Fatal("the connection of the pull in flight was closed under it")
	case <-time.After(300 * time.Millisecond):
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("the server never saw the retired client's connection close")
	}
	b.cl.mu.Lock()
	defer b.cl.mu.Unlock()
	if len(b.cl.uses) != 0 {
		t.Fatalf("%d clients still tracked after their last pull returned", len(b.cl.uses))
	}
}

func TestOverTLSAStalledFirstAddressGivesTheNextAttemptToTheSecond(t *testing.T) {

	set(t, &pullTimeout, atLeast(300*time.Millisecond, 20, linkTime(t)))
	set(t, &pullTLSTimeout, max(pullTLSTimeout, 2*pullTimeout))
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
	if got := b.book.Addrs(a.node()); got[0] != stall.Addr().String() {
		t.Fatalf("addresses: %v", got)
	}
	if _, err := b.pull(room, a, node.PullOpts{}); err == nil {
		t.Fatal("the stalled address answered")
	}
	if _, err := b.pull(room, a, node.PullOpts{}); err != nil {
		t.Fatalf("the next attempt: %v", err)
	}
}
