package node

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func TestTheAddressRuleForAddressesFromOtherMachines(t *testing.T) {
	t.Parallel()
	ok := []string{
		"192.168.1.5:7423", "10.0.0.5:7423", "172.16.4.2:7423",
		"100.101.102.103:7423", "[fd7a:115c:a1e0::1]:7423",
		"198.51.100.7:40001", "[2001:db8::1]:7423", "203.0.113.9:443",
		"laptop.tail1234.ts.net:7423", "hub.example.com:443", "macbook.local:7423",
		"[64:ff9b::c633:6407]:7423", "[2002:c633:6407::1]:7423",
	}
	bad := []string{
		"127.0.0.1:7423", "127.9.9.9:7423", "[::1]:7423", "[::ffff:127.0.0.1]:7423",
		"169.254.169.254:80", "169.254.1.1:7423", "[fe80::1]:7423", "[fe80::1%25en0]:7423",
		"0.0.0.0:7423", "0.1.2.3:7423", "[::]:7423", "224.0.0.1:7423", "[ff02::1]:7423", "255.255.255.255:7423",
		"10.0.0.1:445", "192.168.1.1:22", "10.0.0.1:80", "10.0.0.1:0", "10.0.0.1:65536",
		"localhost:7423", "a.localhost:7423", "127.1:7423", "0x7f.1:7423", "2130706433:7423",
		"", "nohost", ":7423", "a b:7423", strings.Repeat("a", 300) + ":7423",

		"[64:ff9b::7f00:1]:7423", "[64:ff9b::a9fe:a9fe]:7423", "[64:ff9b::a00:1]:445",
		"[64:ff9b:1::7f00:1]:7423", "[64:ff9b:1::c633:6407]:7423",
		"[2002:7f00:1::1]:7423", "[2002:a9fe:a9fe::1]:7423", "[2002:0:1::1]:7423",
		"[::127.0.0.1]:7423", "[::7f00:1]:7423", "[::c633:6407]:7423",
		"[::ffff:0:7f00:1]:7423", "[::ffff:0:c633:6407]:7423",
		"[::ffff:169.254.169.254]:7423", "[::ffff:0.0.0.0]:7423",
	}
	for _, a := range ok {
		if why := addrbook.Refusal(a); why != "" {
			t.Errorf("%q refused: %s", a, why)
		}
	}
	for _, a := range bad {
		if addrbook.Refusal(a) == "" {
			t.Errorf("%q accepted", a)
		}
	}
	if !strings.Contains(addrbook.Refusal("127.0.0.1:7423"), "loopback") || !strings.Contains(addrbook.Refusal("10.0.0.1:22"), "port") {
		t.Error("the reasons do not say why")
	}
}

var bookT0 = time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)

func TestAddressesFromOtherMachinesAreFilteredAsTheyReachTheBook(t *testing.T) {
	t.Parallel()
	b := addrbook.NewBook()
	b.Heard(wNode, []string{"127.0.0.1:22", "192.168.1.5:7423", "evil.example:22", "laptop.ts.net:7423"}, bookT0)
	if got := b.Addrs(wNode); !slices.Equal(got, []string{"192.168.1.5:7423", "laptop.ts.net:7423"}) {
		t.Fatalf("its own word: %v", got)
	}
	other := wNode[:63] + "e"
	b.Listed(other, []string{"[::1]:7423", "169.254.169.254:80", "10.1.2.3:7423"}, bookT0)
	if got := b.Addrs(other); !slices.Equal(got, []string{"10.1.2.3:7423"}) {
		t.Fatalf("a third party's word: %v", got)
	}
	if given, why := b.Rule(other, "10.1.2.3:7423"); given || why != "" {
		t.Fatalf("a third party's LAN address: given %v, refused %q", given, why)
	}
	b.Learn(other, []string{"127.0.0.1:7424"}, bookT0)
	if given, why := b.Rule(other, "127.0.0.1:7424"); !given || why != "" {
		t.Fatal("an invite's address is not given")
	}
	b.Heard(wNode, []string{"127.0.0.1:22"}, bookT0.Add(time.Hour))
	if got := b.Addrs(wNode); len(got) != 0 {
		t.Fatalf("a refused list did not replace its own earlier one: %v", got)
	}

	b.Heard(wNode, []string{"127.0.0.1:7423", "[::1]:7423"}, bookT0.Add(2*time.Hour))
	third := wNode[:63] + "f"
	b.Listed(third, []string{"127.0.0.1:7425"}, bookT0)
	if len(b.Addrs(wNode)) != 0 || len(b.Addrs(third)) != 0 {
		t.Fatalf("loopback kept: %v %v", b.Addrs(wNode), b.Addrs(third))
	}
	if ps := b.Peers([]string{other}); len(ps) != 1 || !slices.Equal(ps[0].Addrs, []string{"10.1.2.3:7423"}) {
		t.Fatalf("listed to others: %+v", ps)
	}
}

func TestAMembersAddressesAndThePeersItListsAreFilteredInTheExchange(t *testing.T) {
	t.Parallel()
	clock := lclock()
	net := newMemNet()
	a := newPNode(t, net, "a", newLNode(t, "a", clock))
	b := newPNode(t, net, "b", newLNode(t, "b", clock))
	c := newPNode(t, net, "c", newLNode(t, "c", clock))
	for _, p := range []*pnode{a, b, c} {
		p.opts.Book = addrbook.NewBook()
		p.attach()
	}
	b.opts.Addrs = func() []string {
		return []string{"127.0.0.1:22", "169.254.169.254:80", "10.0.0.7:7423", "bee.example:7423"}
	}
	b.attach()
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee", History: true})
	for _, p := range []*pnode{b, c} {
		p.pin(room, a.lnode)
		p.pull(room, a.lnode)
	}
	b.mustPull(room, a, PullOpts{})
	if got := a.opts.Book.Addrs(b.id); !slices.Equal(got, []string{"10.0.0.7:7423", "bee.example:7423"}) {
		t.Fatalf("a kept %v of b's own word", got)
	}
	net.tamper = func(from, _ string, resp *wire.PullResponse) {
		if from == c.id && resp.Peers != nil {
			resp.Peers = []wire.PullPeer{{Node: b.id, Addrs: []string{"127.0.0.1:7423", "[fe80::1]:7423", "10.9.9.9:139", "10.9.9.9:7423"}}}
		}
	}
	c.mustPull(room, a, PullOpts{})
	if got := c.opts.Book.Addrs(b.id); !slices.Equal(got, []string{"10.9.9.9:7423"}) {
		t.Fatalf("c kept %v of a's word on b", got)
	}
}

func TestANameFromAnotherMachineIsLookedUpOnceAndOnlyAddressesThatPassAreDialled(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	lookups := 0
	answer := []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("169.254.169.254"),
		netip.MustParseAddr("192.168.1.9"), netip.MustParseAddr("::ffff:10.0.0.3")}
	resolve := func(_ context.Context, host string) ([]netip.Addr, error) {
		lookups++
		return answer, nil
	}
	got, err := addrbook.DialTargets(ctx, "hub.example:7423", false, resolve)
	if err != nil || lookups != 1 || !slices.Equal(got, []string{"192.168.1.9:7423", "10.0.0.3:7423"}) {
		t.Fatalf("%v %v after %d lookups", got, err, lookups)
	}
	answer = []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("64:ff9b::7f00:1")}
	if _, err := addrbook.DialTargets(ctx, "hub.example:7423", false, resolve); !errors.Is(err, wire.ErrAddrRefused) {
		t.Fatalf("a name that resolves to loopback: %v", err)
	}
	n := lookups
	if _, err := addrbook.DialTargets(ctx, "evil.example:22", false, resolve); !errors.Is(err, wire.ErrAddrRefused) || lookups != n {
		t.Fatalf("a refused port was looked up: %v", err)
	}
	if got, err := addrbook.DialTargets(ctx, "localhost:7423", true, resolve); err != nil || !slices.Equal(got, []string{"localhost:7423"}) || lookups != n {
		t.Fatalf("an invite's address: %v %v", got, err)
	}
}

func TestStoredAddressesTheRuleRefusesLoadAndCountAsAnotherMachinesWord(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := store.Open(t.TempDir() + "/a2p2.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SetPeerAddrs(ctx, wNode, []store.PeerAddr{
		{Node: wNode, Addr: "127.0.0.1:22", Source: store.AddrSelf, Seen: bookT0},
		{Node: wNode, Addr: "192.168.1.5:7423", Source: store.AddrPeer, Seen: bookT0},
	}); err != nil {
		t.Fatal(err)
	}
	b, err := addrbook.LoadBook(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if got := b.Addrs(wNode); len(got) != 2 {
		t.Fatalf("loaded %v", got)
	}
	for _, a := range b.Addrs(wNode) {
		given, why := b.Rule(wNode, a)
		if (why == "") != (a == "192.168.1.5:7423") {
			t.Errorf("%s: refused %q", a, why)
		}
		if _, err := addrbook.DialTargets(ctx, a, given, nil); (err == nil) != (a == "192.168.1.5:7423") {
			t.Errorf("%s: %v", a, err)
		}
	}
	if h := b.Held(wNode); len(h) != 1 || h[0].Addr != "127.0.0.1:22" || h[0].Why == "" {
		t.Fatalf("held and not dialled: %+v", h)
	}

	vNode := strings.Repeat("d", 64)
	if err := st.SetPeerAddrs(ctx, vNode, []store.PeerAddr{
		{Node: vNode, Addr: "127.0.0.1:7423", Source: store.AddrSelf, Seen: bookT0, Good: true},
		{Node: vNode, Addr: "hub.example:7423", Source: store.AddrSelf, Seen: bookT0, Good: true},
	}); err != nil {
		t.Fatal(err)
	}
	if b, err = addrbook.LoadBook(ctx, st); err != nil {
		t.Fatal(err)
	}
	if given, why := b.Rule(vNode, "127.0.0.1:7423"); given || why == "" {
		t.Fatal("a verified loopback address is dialled after a restart")
	}
	if h := b.Held(vNode); len(h) != 1 || h[0].Addr != "127.0.0.1:7423" {
		t.Fatalf("held for the verified rows: %+v", h)
	}
	if given, _ := b.Rule(vNode, "hub.example:7423"); given {
		t.Fatal("a verified name is dialled unchecked")
	}
	b.Learn(wNode, []string{"127.0.0.1:22"}, time.Time{})
	if given, why := b.Rule(wNode, "127.0.0.1:22"); !given || why != "" {
		t.Fatal("given again by an invite, still not dialled")
	}
	if h := b.Held(wNode); len(h) != 0 {
		t.Fatalf("held after the invite: %+v", h)
	}
}

func TestAListenerOfSixtyFourMembersOnALANKeepsAndListsEveryMembersAddress(t *testing.T) {
	t.Parallel()
	b := addrbook.NewBook()
	var nodes []string
	for i := range 64 {
		n := fmt.Sprintf("%064x", 0xbeef00+i)
		nodes = append(nodes, n)
		b.Heard(n, []string{fmt.Sprintf("192.168.%d.%d:7423", i/200, 10+i%200)}, bookT0)
	}
	if ps := b.Peers(nodes); len(ps) != wire.MaxPeersListed {
		t.Fatalf("%d of 64 members listed", len(ps))
	}
}

func TestGivenAddressesStayInMemoryAcrossRestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dbPath := t.TempDir() + "/a2p2.db"
	st, err := store.OpenTest(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	b, err := addrbook.LoadBook(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	b.Learn(wNode, []string{"127.0.0.1:7423"}, bookT0)
	if given, why := b.Rule(wNode, "127.0.0.1:7423"); !given || why != "" {
		t.Fatalf("before restart: given=%v why=%q", given, why)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st2, err := store.OpenTest(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	b2, err := addrbook.LoadBook(ctx, st2)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(b2.Addrs(wNode), "127.0.0.1:7423") {
		t.Fatalf("after restart: address vanished from book: %v", b2.Addrs(wNode))
	}
	given, why := b2.Rule(wNode, "127.0.0.1:7423")
	if given || why == "" {
		t.Fatalf("after restart: given=%v why=%q, want in-memory only", given, why)
	}
	if _, err := addrbook.DialTargets(ctx, "127.0.0.1:7423", given, nil); !errors.Is(err, wire.ErrAddrRefused) {
		t.Fatalf("DialTargets after restart: %v", err)
	}
}

func TestAnInvitesAddressesAreDialledAsGivenOnlyOnceTheJoinIsAccepted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := lclock()
	jn := newJoinNet()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	room := a.create("team")
	jn.serve(a)
	token := a.invite(room, "member", true)
	book := addrbook.NewBook()
	j := b.joiner(jn)
	s, err := OpenSurface(ctx, b.m, b.r, SurfaceOpts{Name: "b", Book: book, Joiner: j, Network: Network{State: NetworkOutbound}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.JoinPreview(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if got := book.Addrs(a.id); len(got) != 0 {
		t.Fatalf("a preview put %v in the book", got)
	}
	if given, _ := book.Rule(a.id, addrOf(a)); given {
		t.Fatal("a preview marked the invite's address as given")
	}
	if _, err := s.JoinAccept(ctx, token, p.ID, 0); err != nil {
		t.Fatal(err)
	}
	if given, why := book.Rule(a.id, addrOf(a)); !given || why != "" {
		t.Fatalf("after the accept: given %v, refused %q, book %v", given, why, book.Addrs(a.id))
	}
}
