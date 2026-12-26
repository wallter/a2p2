package peer

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func TestOverTLSDialsToUnverifiedAddressesShareOneBudget(t *testing.T) {
	t.Parallel()
	var accepted atomic.Int64
	b := newPM(t, "bob", false)
	var peers []string
	for i := 0; i < 3; i++ {
		peer := newID(t).NodeID()
		peers = append(peers, peer)
		var addrs []string
		for j := 0; j < wire.MaxAddrs; j++ {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { ln.Close() })
			go func() {
				for {
					c, err := ln.Accept()
					if err != nil {
						return
					}
					accepted.Add(1)
					c.Close()
				}
			}()
			addrs = append(addrs, ln.Addr().String())
		}
		b.book.Replace(peer, addrs, time.Now())
	}
	for _, p := range peers {
		_, _ = b.cl.Pull(bg, p, &wire.PullRequest{V: wire.PullVersion, Room: tRoom, Sum: strings.Repeat("0", 96),
			Log: wire.PullLog{Heads: []string{tHead}}})
	}
	if n := accepted.Load(); n > 9 {
		t.Fatalf("%d dials to unverified addresses at once", n)
	}
}

func TestTheDialRefusesARefusedNameBeforeItChargesTheBudgets(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := store.OpenTest(t.TempDir() + "/a2p2.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	peer := newID(t).NodeID()
	name := "localhost:7423"
	if err := st.SetPeerAddrs(ctx, peer, []store.PeerAddr{{Node: peer, Addr: name, Source: store.AddrSelf, Seen: time.Now(), Good: true}}); err != nil {
		t.Fatal(err)
	}
	book, err := addrbook.LoadBook(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	cl := NewPullClient(newID(t), book)
	t.Cleanup(cl.Close)
	cl.Resolve = func(context.Context, string) ([]netip.Addr, error) {
		t.Error("a refused name was looked up")
		return nil, errors.New("no lookups in this test")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+name+pathPullV3, bytes.NewReader(nil))
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := cl.client(peer).Do(req); !errors.Is(err, wire.ErrAddrRefused) {
			t.Fatalf("a refused name: %v", err)
		}
	}
	for i := range int(pullPeerDialBurst) {
		if ok, _ := cl.peerDials.take(peer); !ok {
			t.Fatalf("the member's share lost tokens to a refused name: only %d left", i)
		}
	}
}

func TestAVerifiedNameIsChargedToTheDialBudgets(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := store.OpenTest(t.TempDir() + "/a2p2.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	peer := newID(t).NodeID()
	name := "peer.example:7423"
	if err := st.SetPeerAddrs(ctx, peer, []store.PeerAddr{{Node: peer, Addr: name, Source: store.AddrSelf, Seen: time.Now(), Good: true}}); err != nil {
		t.Fatal(err)
	}
	book, err := addrbook.LoadBook(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	cl := NewPullClient(newID(t), book)
	t.Cleanup(cl.Close)
	lookups := 0
	cl.Resolve = func(context.Context, string) ([]netip.Addr, error) {
		lookups++
		return nil, errors.New("no lookups in this test")
	}
	for {
		if ok, _ := cl.peerDials.take(peer); !ok {
			break
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+name+pathPullV3, bytes.NewReader(nil))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.client(peer).Do(req); !errors.Is(err, wire.ErrDialBudget) {
		t.Fatalf("a verified name with the budget spent: %v", err)
	}
	if lookups != 0 {
		t.Fatalf("the name was looked up %d times with the budget spent", lookups)
	}
}

func TestAVerifiedLiteralAddressIsDialledWithTheBudgetsSpent(t *testing.T) {
	t.Parallel()
	a, b := newPM(t, "a", true), newPM(t, "b", true)
	room := group(t, a, b)
	b.mustPull(room, a, node.PullOpts{})
	if !slices.ContainsFunc(b.book.Dial(a.node()), func(d addrbook.DialAddr) bool { return d.Addr == a.addr && d.Good }) {
		t.Fatal("a's address is not marked verified")
	}
	b.cl.client(a.node()).CloseIdleConnections()
	for {
		if ok, _ := b.cl.peerDials.take(a.node()); !ok {
			break
		}
	}
	for {
		if ok, _ := b.cl.dials.take(""); !ok {
			break
		}
	}
	b.mustPull(room, a, node.PullOpts{})
}

func TestOverTLSOneMembersUnverifiedAddressesDoNotSpendAnothersDials(t *testing.T) {
	t.Parallel()
	cl := NewPullClient(newID(t), addrbook.NewBook())
	t.Cleanup(cl.Close)
	spent := 0
	for range 20 {
		if ok, _ := cl.peerDials.take("noisy"); ok {
			if ok, _ := cl.dials.take(""); ok {
				spent++
			}
		}
	}
	if spent != int(pullPeerDialBurst) {
		t.Fatalf("one peer spent %d dials at once, want %v", spent, pullPeerDialBurst)
	}
	if ok, _ := cl.peerDials.take("quiet"); !ok {
		t.Fatal("another peer had no share left")
	}
	if ok, _ := cl.dials.take(""); !ok {
		t.Fatal("the machine's budget was spent by one peer")
	}
}

func TestADialTheMachinesBudgetRefusesCostsTheMemberNothing(t *testing.T) {
	t.Parallel()
	book := addrbook.NewBook()
	peer := newID(t).NodeID()
	book.Listed(peer, []string{"192.0.2.1:7423"}, time.Now())
	cl := NewPullClient(newID(t), book)
	t.Cleanup(cl.Close)
	for {
		if ok, _ := cl.dials.take(""); !ok {
			break
		}
	}
	if _, err := cl.Pull(bg, peer, &wire.PullRequest{V: wire.PullVersion}); err == nil {
		t.Fatal("a pull with the machine's budget spent was sent")
	}
	for i := range int(pullPeerDialBurst) {
		if ok, _ := cl.peerDials.take(peer); !ok {
			t.Fatalf("the member's share lost a token: only %d left", i)
		}
	}
}
