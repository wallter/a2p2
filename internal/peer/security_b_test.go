package peer

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/surfacetest"
	"github.com/wallter/a2p2/internal/wire"
)

type inRec struct {
	dbH
	r    *node.Rooms
	mu   sync.Mutex
	keys map[string]int
}

func (h *inRec) SharesRoom(n string) bool { return h.r.SharesRoom(n) }
func (h *inRec) Inbound(from, _ string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.keys[from]++
}
func (h *inRec) count(n string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.keys[n]
}

func TestOverTLSAStrangersRequestIsNotRecordedAsConnectedIn(t *testing.T) {
	t.Parallel()
	a, b := newPM(t, "a", true), newPM(t, "b", true)
	group(t, a, b)
	h := &inRec{dbH: dbH{a.h, node.NewDialBackServer(a.r, NewProber(a.id))}, r: a.r, keys: map[string]int{}}
	addr := serve(t, a.id, h, nil)
	for i := range 3 {
		x := newPM(t, "x", false)
		x.book.Replace(a.node(), []string{addr}, time.Now())
		if _, err := x.cl.DialBack(bg, a.node(), []string{"127.0.0.1:1"}); err == nil {
			t.Fatalf("stranger %d was answered", i)
		}
		if n := h.count(x.node()); n != 0 {
			t.Fatalf("stranger %d recorded as connected in %d times", i, n)
		}
	}
	forget(b.book, a.node())
	b.book.Replace(a.node(), []string{addr}, time.Now())
	if _, err := b.cl.DialBack(bg, a.node(), []string{"127.0.0.1:1"}); err != nil {
		t.Fatal(err)
	}
	if h.count(b.node()) == 0 {
		t.Fatal("a member's request was not recorded")
	}
}

type counter struct {
	ln   net.Listener
	mu   sync.Mutex
	from []string
}

func newCounter(t *testing.T) *counter {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := &counter{ln: ln}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			c.mu.Lock()
			c.from = append(c.from, conn.RemoteAddr().String())
			c.mu.Unlock()
			conn.Close()
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return c
}

func (c *counter) none(t *testing.T) bool {
	t.Helper()
	conn, err := net.Dial("tcp", c.ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	mine := conn.LocalAddr().String()
	conn.Close()
	surfacetest.Eventually(t, 10*time.Second, "the control connection", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return slices.Contains(c.from, mine)
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.from) == 1
}

func TestTheNoConnectionHelperFailsAfterOneForbiddenConnection(t *testing.T) {
	t.Parallel()
	c := newCounter(t)
	conn, err := net.Dial("tcp", c.ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if c.none(t) {
		t.Fatal("none() passed after a connection")
	}
	if c2 := newCounter(t); !c2.none(t) {
		t.Fatal("none() failed with no connection")
	}
}

func TestOverTLSAnAddressOnLoopbackFromAnotherMachinesWordIsNeverDialled(t *testing.T) {
	t.Parallel()
	a, b := newPM(t, "a", true), newPM(t, "b", true)
	room := group(t, a, b)
	probe := newCounter(t)
	ctx := context.Background()
	st, err := store.OpenTest(t.TempDir() + "/a2p2.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SetPeerAddrs(ctx, a.node(), []store.PeerAddr{
		{Node: a.node(), Addr: probe.ln.Addr().String(), Source: store.AddrSelf, Seen: time.Now()},
		{Node: a.node(), Addr: "probe.example:" + portOf(probe.ln), Source: store.AddrSelf, Seen: time.Now(), Good: true},
		{Node: a.node(), Addr: a.addr, Source: store.AddrPeer, Seen: time.Now()},
	}); err != nil {
		t.Fatal(err)
	}
	book, err := addrbook.LoadBook(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	book.Learn(a.node(), []string{a.addr}, time.Time{})
	if h := book.Held(a.node()); len(h) != 1 || h[0].Addr != probe.ln.Addr().String() {
		t.Fatalf("held and not dialled: %+v", h)
	}
	cl := NewPullClient(b.id, book)
	t.Cleanup(cl.Close)
	lookups := 0
	cl.Resolve = func(context.Context, string) ([]netip.Addr, error) {
		lookups++
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	x := node.NewExchange(b.r, cl, node.ExchangeOpts{Book: book})
	if _, err := x.Pull(ctx, room, a.node(), node.PullOpts{}); err != nil {
		t.Fatalf("b pulls from a: %v", err)
	}
	if !probe.none(t) {
		t.Fatal("a loopback address from another machine's word was dialled")
	}
	if lookups != 1 {
		t.Fatalf("%d lookups of the name, want 1", lookups)
	}
}

func TestOverTLSAMembersOwnLoopbackAddressIsNeverDialledHoweverItConnected(t *testing.T) {
	a, b, c := newPM(t, "a", true), newPM(t, "b", false), newPM(t, "c", false)
	room := group(t, a, b, c)
	own, listed := newCounter(t), newCounter(t)

	bx := node.NewExchange(b.r, b.cl, node.ExchangeOpts{Book: b.book, Addrs: func() []string { return []string{own.ln.Addr().String()} }})
	if _, err := bx.Pull(bg, room, a.node(), node.PullOpts{}); err != nil {
		t.Fatal(err)
	}

	cx := node.NewExchange(c.r, c.cl, node.ExchangeOpts{Book: c.book, Addrs: func() []string { return []string{listed.ln.Addr().String()} }})
	if _, err := cx.Pull(bg, room, a.node(), node.PullOpts{}); err != nil {
		t.Fatal(err)
	}
	forget(b.book, c.node())
	b.mustPull(room, a, node.PullOpts{})
	for range 2 {
		_, _ = a.x.Pull(bg, room, b.node(), node.PullOpts{})
		_, _ = b.x.Pull(bg, room, c.node(), node.PullOpts{})
	}
	if !own.none(t) {
		t.Fatal("a member's own loopback address was dialled")
	}
	if !listed.none(t) {
		t.Fatal("a loopback address listed for a member was dialled")
	}
}

func TestOverTLSTwoMachinesOnOneComputerWorkThroughTheInvitesAddress(t *testing.T) {
	t.Parallel()
	a, b := newPM(t, "a", true), newPM(t, "b", true)
	room := group(t, a, b)
	runSched(t, a, b)
	fromB, fromA := b.send(room, "from b", false), a.send(room, "from a", false)
	surfacetest.Eventually(t, 10*time.Second, "both messages on both machines", func() bool {
		return a.holds(room, fromB) && b.holds(room, fromA)
	})
	if given, why := a.book.Rule(b.node(), b.addr); given || why == "" {
		t.Fatalf("a would dial b's own loopback address: given %v, refused %q", given, why)
	}
	if got, err := addrbook.DialTargets(bg, "192.168.1.5:7423", false, nil); err != nil || len(got) != 1 {
		t.Fatalf("a LAN address: %v %v", got, err)
	}
}

func TestOverTLSThreeMachinesOnOneComputerReachEachOtherThroughTheInviter(t *testing.T) {
	t.Parallel()
	a, b, c := newPM(t, "a", true), newPM(t, "b", true), newPM(t, "c", true)
	room := group(t, a, b, c)
	runSched(t, a, b, c)
	fromB, fromC := b.send(room, "from b", false), c.send(room, "from c", false)
	surfacetest.Eventually(t, 10*time.Second, "each message on the other machines", func() bool {
		return a.holds(room, fromB) && c.holds(room, fromB) && a.holds(room, fromC) && b.holds(room, fromC)
	})
	if got := b.book.Addrs(c.node()); len(got) != 0 {
		t.Fatalf("b holds c at %v", got)
	}
	if got := c.book.Addrs(b.node()); len(got) != 0 {
		t.Fatalf("c holds b at %v", got)
	}
}

func TestAFileClientCannotDialAStoredAddressThatThePullsRefuse(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := store.OpenTest(t.TempDir() + "/a2p2.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	n := newID(t).NodeID()
	if err := st.SetPeerAddrs(ctx, n, []store.PeerAddr{{Node: n, Addr: "127.0.0.1:7423", Source: store.AddrSelf, Seen: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	book, err := addrbook.LoadBook(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	pc := NewPullClient(newID(t), book)
	t.Cleanup(pc.Close)
	if NewFileClient(pc).CanDial(n) {
		t.Fatal("a refused stored address counts as one the file client can dial")
	}
	book.Learn(n, []string{"127.0.0.1:7423"}, time.Time{})
	if !NewFileClient(pc).CanDial(n) {
		t.Fatal("an invite's address cannot be dialled")
	}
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

func portOf(ln net.Listener) string {
	_, p, _ := net.SplitHostPort(ln.Addr().String())
	return p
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
