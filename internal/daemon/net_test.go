package daemon

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestAdvertisedAddressesAreIPv4AndGlobalIPv6WithoutLinkLocalOrNeedlessTemporaries(t *testing.T) {
	t.Parallel()
	a := func(ip, iface string, temp, unusable bool) ifAddr {
		return ifAddr{IP: netip.MustParseAddr(ip), Iface: iface, Temporary: temp, Unusable: unusable}
	}
	got := chooseAdvertised([]ifAddr{
		a("127.0.0.1", "lo0", false, false),
		a("::1", "lo0", false, false),
		a("192.168.1.5", "en0", false, false),
		a("169.254.3.4", "en0", false, false),
		a("fe80::1", "en0", false, false),
		a("2001:db8:1::5", "en0", false, false),
		a("2001:db8:1::abcd", "en0", true, false),
		a("2001:db8:1::dead", "en0", false, true),
		a("2001:db8:2::77", "en1", true, false),
		a("fd12:3456:789a::5", "en0", false, false),
	}, 7423)
	want := []string{"192.168.1.5:7423", "[2001:db8:1::5]:7423", "[2001:db8:2::77]:7423", "[fd12:3456:789a::5]:7423"}
	if !slices.Equal(got, want) {
		t.Fatalf("advertised %v\nwant %v", got, want)
	}
}

func TestAUniqueLocalAddressIsDialledOnlyFromTheSameSite(t *testing.T) {
	t.Parallel()
	usable := usableFrom([]ifAddr{{IP: netip.MustParseAddr("fd12:3456:789a:1::5")}})
	for addr, want := range map[string]bool{
		"[fd12:3456:789a:2::9]:7423": true,
		"[fd99:1::9]:7423":           false,
		"[2001:db8::9]:7423":         true,
		"192.0.2.4:7423":             true,
		"host.example:7423":          true,
	} {
		if usable(addr) != want {
			t.Errorf("%s: %v", addr, !want)
		}
	}
	if usableFrom(nil)("[fd12::1]:7423") {
		t.Fatal("a machine with no unique-local address dials one")
	}
}

func TestThePeerListenerOnAnUnspecifiedHostTakesIPv4AndIPv6(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	for _, host := range []string{"127.0.0.1", "::1"} {
		c, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), time.Second)
		if err != nil {
			if host == "::1" {
				if probe, perr := net.Listen("tcp6", "[::1]:0"); perr != nil {
					t.Skip("no IPv6 loopback here")
				} else {
					probe.Close()
				}
			}
			t.Fatalf("%s: %v", host, err)
		}
		c.Close()
	}
}

func TestAConfiguredIPv6AddressIsNotAdvertisedUnderAnIPv4OnlyDecision(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	cfg := Config{Advertise: []string{"192.0.2.1:7423", "[2001:db8::1]:7423", "host.example:7423"}}
	addrs, dropped := advertised(cfg, ln, true)
	if !slices.Equal(addrs, []string{"192.0.2.1:7423", "host.example:7423"}) || len(dropped) != 1 ||
		!strings.Contains(dropped[0], "[2001:db8::1]:7423 (an IPv6 address; the listener takes IPv4 only)") {
		t.Fatalf("IPv4 only: %v, dropped %v", addrs, dropped)
	}
	if addrs, dropped := advertised(cfg, ln, false); len(addrs) != 3 || len(dropped) != 0 {
		t.Fatalf("both families: %v, dropped %v", addrs, dropped)
	}
}

func TestAnAdvertiseEntryThatIsNotHostPortIsNotAdvertised(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	cfg := Config{Advertise: []string{"192.0.2.1:7423", "https://a2p2.example/l"}}
	addrs, dropped := advertised(cfg, ln, false)
	if !slices.Equal(addrs, []string{"192.0.2.1:7423"}) || len(dropped) != 1 ||
		!strings.Contains(dropped[0], "https://a2p2.example/l (not host:port)") {
		t.Fatalf("%v, dropped %v", addrs, dropped)
	}
}

func TestAnIPv4OnlyDecisionAdvertisesNoIPv6(t *testing.T) {
	t.Parallel()
	addrs := []ifAddr{{IP: netip.MustParseAddr("192.168.1.5"), Iface: "en0"}, {IP: netip.MustParseAddr("2001:db8:1::5"), Iface: "en0"}}
	if got := advertisable(addrs, 7423, true); !slices.Equal(got, []string{"192.168.1.5:7423"}) {
		t.Fatalf("IPv4 only: %v", got)
	}
	if got := advertisable(addrs, 7423, false); len(got) != 2 {
		t.Fatalf("both: %v", got)
	}
	if got := FamiliesText("192.168.1.5:7423"); !strings.Contains(got, "IPv4 only") {
		t.Fatalf("%q", got)
	}
	if got := FamiliesText("0.0.0.0:7423"); !strings.Contains(got, "IPv4 and IPv6") || !strings.Contains(got, "For IPv4 only") || !strings.Contains(got, "a2p2 net on ") {
		t.Fatalf("%q", got)
	}
}

func TestAdvertisedAddressesRankDefaultAndOverlayBeforeBridgesAndReportCut(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	p := strconv.Itoa(port)

	// Two LAN addresses, ten bridges (ahead of overlay in interface order), and one overlay (point-to-point) address.
	var ifs []ifAddr
	ifs = append(ifs,
		ifAddr{IP: netip.MustParseAddr("192.168.1.10"), Iface: "eth0"},
		ifAddr{IP: netip.MustParseAddr("10.0.0.20"), Iface: "eth1"},
	)
	for i := range 10 {
		name := "br-abc" + strconv.Itoa(i)
		if i == 0 {
			name = "docker0"
		}
		ifs = append(ifs, ifAddr{IP: netip.MustParseAddr("172.18." + strconv.Itoa(i) + ".1"), Iface: name})
	}
	ifs = append(ifs, ifAddr{IP: netip.MustParseAddr("100.64.0.9"), Iface: "tailscale0", PointToPoint: true})

	defaults := []netip.Addr{netip.MustParseAddr("10.0.0.20")}
	addrs, dropped := advertisedFrom(Config{}, ln, false, ifs, defaults)

	if len(addrs) != 8 {
		t.Fatalf("got %d advertised addrs (%v), want 8", len(addrs), addrs)
	}
	// Rank 1: default route source (10.0.0.20), Rank 2: overlay (100.64.0.9), Rank 3: other LAN (192.168.1.10), Rank 4: 5 of 10 bridges.
	wantPrefix := []string{"10.0.0.20:" + p, "100.64.0.9:" + p, "192.168.1.10:" + p}
	if !slices.Equal(addrs[:3], wantPrefix) {
		t.Fatalf("first 3 advertised = %v, want %v", addrs[:3], wantPrefix)
	}
	if len(dropped) != 5 {
		t.Fatalf("got %d dropped (%v), want 5 cut bridges reported", len(dropped), dropped)
	}
	for i := 5; i < 10; i++ {
		wantCut := "172.18." + strconv.Itoa(i) + ".1:" + p
		if !slices.ContainsFunc(dropped, func(s string) bool { return strings.Contains(s, wantCut) }) {
			t.Errorf("cut address %s missing from NotAdvertised: %v", wantCut, dropped)
		}
	}

	// Within a rank, alternate IPv4 and IPv6, with global IPv6 before unique-local.
	mixed := []ifAddr{
		{IP: netip.MustParseAddr("192.168.1.1"), Iface: "eth0"},
		{IP: netip.MustParseAddr("192.168.1.2"), Iface: "eth0"},
		{IP: netip.MustParseAddr("fd12:3456:789a::1"), Iface: "eth0"},
		{IP: netip.MustParseAddr("2001:db8:1::1"), Iface: "eth0"},
	}
	gotMixed := chooseAdvertisedWith(mixed, 7423, nil)
	wantMixed := []string{"192.168.1.1:7423", "[2001:db8:1::1]:7423", "192.168.1.2:7423", "[fd12:3456:789a::1]:7423"}
	if !slices.Equal(gotMixed, wantMixed) {
		t.Fatalf("within-rank order = %v, want %v", gotMixed, wantMixed)
	}

	// Duplicate IP appearing on a bridge first and an overlay later keeps the better rank.
	dup := []ifAddr{
		{IP: netip.MustParseAddr("100.64.1.2"), Iface: "br-dup"},
		{IP: netip.MustParseAddr("192.168.1.5"), Iface: "eth0"},
		{IP: netip.MustParseAddr("100.64.1.2"), Iface: "wg0", PointToPoint: true},
	}
	gotDup := chooseAdvertisedWith(dup, 7423, nil)
	wantDup := []string{"100.64.1.2:7423", "192.168.1.5:7423"}
	if !slices.Equal(gotDup, wantDup) {
		t.Fatalf("duplicate IP rank = %v, want %v", gotDup, wantDup)
	}
}

func TestAdvertisedAddressesRefreshOnInterfaceChange(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("starts daemons")
	}
	b := newMachine(t, "beta")

	var mu sync.Mutex
	curIfs := []ifAddr{{IP: netip.MustParseAddr("192.0.2.10"), Iface: "eth0"}}
	getIfs := func() []ifAddr {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(curIfs)
	}

	home, err := os.MkdirTemp(surfacetest.SockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	if err := SaveConfig(home, Config{Name: "alpha", UI: "127.0.0.1:0"}); err != nil {
		t.Fatal(err)
	}
	unspecLn, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unspecLn.Close() })
	port := strconv.Itoa(unspecLn.Addr().(*net.TCPAddr).Port)
	oldAddr := "192.0.2.10:" + port
	newAddr := "192.0.2.20:" + port

	s := &stableListener{ln: unspecLn}
	go func() {
		for {
			c, err := unspecLn.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			v := s.cur
			s.mu.Unlock()
			if v == nil {
				c.Close()
				continue
			}
			select {
			case v.ch <- c:
			case <-v.done:
				c.Close()
			}
		}
	}()

	a := &machine{t: t, home: home, ln: s}
	a.done = make(chan error, 1)
	ready := make(chan struct{})
	go func() {
		a.done <- RunWith(context.Background(), a.home, "test", RunOpts{
			Listen:       func(string) (net.Listener, error) { return s.view(), nil },
			Ready:        func() { close(ready) },
			Exchange:     func(x *node.Exchange) { a.setX(x) },
			localAddrs:   getIfs,
			defaultAddrs: func() []netip.Addr { return nil },
			schedOpts: node.SchedOpts{
				NetPoll:        50 * time.Millisecond,
				NetSettle:      50 * time.Millisecond,
				NetSignalFloor: 50 * time.Millisecond,
			},
		})
	}()
	select {
	case <-ready:
	case err := <-a.done:
		a.done = nil
		t.Fatalf("daemon did not start: %v", err)
	case <-time.After(60 * time.Second):
		t.Fatal("daemon did not start")
	}
	t.Cleanup(a.stop)
	a.c = Client(a.home)
	a.node = call[localapi.Status](a, "status", localapi.Empty{}).Node
	a.decide(localapi.NetReq{State: node.NetworkOn, Listen: "0.0.0.0:" + port})

	room := call[localapi.Room](b, "room/create", localapi.RoomReq{Room: "team"}).ID
	join(t, b, a, room, localapi.InviteReq{Role: node.RoleAdmin}, false)

	// Confirm initial invite carries oldAddr.
	tok1 := call[localapi.InviteResp](a, "room/invite", localapi.InviteReq{Room: room}).Token
	inv1, err := core.DecodeToken(tok1)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(inv1.Addrs, []string{oldAddr}) {
		t.Fatalf("initial invite addrs = %v, want [%s]", inv1.Addrs, oldAddr)
	}

	// Change the interface list while the daemon is running.
	mu.Lock()
	curIfs = []ifAddr{{IP: netip.MustParseAddr("192.0.2.20"), Iface: "eth0"}}
	mu.Unlock()

	// Next invite must carry newAddr and not oldAddr.
	deadline := time.Now().Add(60 * time.Second)
	var inv2 core.Token
	for {
		tok2 := call[localapi.InviteResp](a, "room/invite", localapi.InviteReq{Room: room}).Token
		inv2, err = core.DecodeToken(tok2)
		if err != nil {
			t.Fatal(err)
		}
		if slices.Equal(inv2.Addrs, []string{newAddr}) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("invite after interface change = %v, want [%s]", inv2.Addrs, newAddr)
		}
		time.Sleep(100 * time.Millisecond)
	}

	// The next pull must carry newAddr and not oldAddr to peer b. A request the
	// scheduler built before the change may arrive after it; the one after that
	// puts it right.
	db, err := store.Open(filepath.Join(b.home, "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	deadline = time.Now().Add(60 * time.Second)
	for {
		if _, err := a.exchange().Pull(context.Background(), room, b.node, node.PullOpts{}); err != nil {
			t.Fatalf("pull: %v", err)
		}
		rows, err := db.PeerAddrs(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range rows {
			if r.Node == a.node {
				got = append(got, r.Addr)
			}
		}
		if slices.Equal(got, []string{newAddr}) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("peer b learned addrs %v for alpha after pull, want [%s]", got, newAddr)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestListenerRetryRecoversWithoutManualRestart(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("starts daemons")
	}
	b := newMachine(t, "beta")

	home, err := os.MkdirTemp(surfacetest.SockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	if err := SaveConfig(home, Config{Name: "alpha", UI: "127.0.0.1:0"}); err != nil {
		t.Fatal(err)
	}
	s := newStableListener(t)
	var attempts atomic.Int32
	// The port stays busy until the fault was seen: on a loaded machine the
	// retries can win against the first look at the status.
	var free atomic.Bool
	listen := func(string) (net.Listener, error) {
		if attempts.Add(1) <= 2 || !free.Load() {
			return nil, errors.New("port busy")
		}
		return s.view(), nil
	}

	a := &machine{t: t, home: home, ln: s}
	a.done = make(chan error, 1)
	ready := make(chan struct{})
	go func() {
		a.done <- RunWith(context.Background(), a.home, "test", RunOpts{
			Listen:      listen,
			Ready:       func() { close(ready) },
			Exchange:    func(x *node.Exchange) { a.setX(x) },
			retryBase:   50 * time.Millisecond,
			retryMax:    200 * time.Millisecond,
			retryMinGap: 50 * time.Millisecond,
		})
	}()
	select {
	case <-ready:
	case err := <-a.done:
		a.done = nil
		t.Fatalf("daemon did not start: %v", err)
	case <-time.After(60 * time.Second):
		t.Fatal("daemon did not start")
	}
	t.Cleanup(a.stop)
	a.c = Client(a.home)
	a.node = call[localapi.Status](a, "status", localapi.Empty{}).Node

	st := a.decide(localapi.NetReq{State: node.NetworkOn, Listen: s.ln.Addr().String()})
	if !strings.Contains(st.Network.Reason, "not listening") {
		t.Fatalf("initial status after failed bind = %+v, want not listening fault", st.Network)
	}
	free.Store(true)

	// Wait for the daemon to recover on its own with no manual restart.
	deadline := time.Now().Add(60 * time.Second) // it starts again for this, slowly on a busy computer
	for {
		var cur localapi.Status
		if err := a.c.Call(context.Background(), "status", localapi.Empty{}, &cur); err == nil &&
			cur.Network.State == node.NetworkOn && cur.Network.Applied == "" && cur.Network.Reason == "" && len(cur.Listen) == 1 {
			break
		}
		if time.Now().After(deadline) {
			cur = call[localapi.Status](a, "status", localapi.Empty{})
			t.Fatalf("fault did not clear automatically: %+v listen=%v attempts=%d", cur.Network, cur.Listen, attempts.Load())
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Confirm a peer connects to the recovered listener end-to-end.
	room := call[localapi.Room](a, "room/create", localapi.RoomReq{Room: "team"}).ID
	join(t, a, b, room, localapi.InviteReq{}, false)
}

type failOnceAcceptListener struct {
	net.Listener
	fail chan error
}

func (l *failOnceAcceptListener) Accept() (net.Conn, error) {
	if err, ok := <-l.fail; ok {
		return nil, err
	}
	return nil, net.ErrClosed
}

func TestListenerRetryRecoversAfterRuntimeAcceptError(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("starts daemons")
	}
	b := newMachine(t, "beta")

	home, err := os.MkdirTemp(surfacetest.SockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	if err := SaveConfig(home, Config{Name: "alpha", UI: "127.0.0.1:0"}); err != nil {
		t.Fatal(err)
	}
	s := newStableListener(t)
	failCh := make(chan error, 1)
	allowRecover := make(chan struct{})
	var calls atomic.Int32
	listen := func(string) (net.Listener, error) {
		switch calls.Add(1) {
		case 1:
			return &failOnceAcceptListener{Listener: s.view(), fail: failCh}, nil
		default:
			select {
			case <-allowRecover:
				return s.view(), nil
			default:
				return nil, errors.New("still recovering")
			}
		}
	}

	a := &machine{t: t, home: home, ln: s}
	a.done = make(chan error, 1)
	ready := make(chan struct{})
	go func() {
		a.done <- RunWith(context.Background(), a.home, "test", RunOpts{
			Listen:      listen,
			Ready:       func() { close(ready) },
			Exchange:    func(x *node.Exchange) { a.setX(x) },
			retryBase:   50 * time.Millisecond,
			retryMax:    200 * time.Millisecond,
			retryMinGap: 50 * time.Millisecond,
		})
	}()
	select {
	case <-ready:
	case err := <-a.done:
		a.done = nil
		t.Fatalf("daemon did not start: %v", err)
	case <-time.After(60 * time.Second):
		t.Fatal("daemon did not start")
	}
	t.Cleanup(a.stop)
	a.c = Client(a.home)
	a.node = call[localapi.Status](a, "status", localapi.Empty{}).Node
	st := a.decide(localapi.NetReq{State: node.NetworkOn, Listen: s.ln.Addr().String()})
	if len(st.Listen) != 1 || st.Network.Reason != "" {
		t.Fatalf("initial status = %+v listen=%v", st.Network, st.Listen)
	}

	// Trigger a non-temporary runtime Accept error.
	failCh <- errors.New("socket broken")

	// Fault must appear AND advertised addresses must stop advertising the dead listener.
	surfacetest.Eventually(t, 60*time.Second, "dead listener to stop advertising and report fault", func() bool {
		var cur localapi.Status
		return a.c.Call(context.Background(), "status", localapi.Empty{}, &cur) == nil &&
			strings.Contains(cur.Network.Reason, "not listening") && len(cur.Listen) == 0
	})

	// Allow recovery and verify fault clears and a peer joins end-to-end.
	close(allowRecover)
	surfacetest.Eventually(t, 60*time.Second, "listener to recover after runtime accept error", func() bool {
		var cur localapi.Status
		return a.c.Call(context.Background(), "status", localapi.Empty{}, &cur) == nil &&
			cur.Network.State == node.NetworkOn && cur.Network.Applied == "" && cur.Network.Reason == "" && len(cur.Listen) == 1
	})

	room := call[localapi.Room](a, "room/create", localapi.RoomReq{Room: "team"}).ID
	join(t, a, b, room, localapi.InviteReq{}, false)
}

func advertised(cfg Config, ln net.Listener, ipv4Only bool) (addrs, dropped []string) {
	if ln == nil {
		return nil, nil
	}
	tcp := ln.Addr().(*net.TCPAddr)
	if len(cfg.Advertise) > 0 || tcp.IP.IsLoopback() || !tcp.IP.IsUnspecified() {
		return advertisedFromAddr(cfg, tcp, ipv4Only, nil, nil)
	}
	return advertisedFromAddr(cfg, tcp, ipv4Only, localAddrs(), defaultSourceAddrs())
}

func advertisedFrom(cfg Config, ln net.Listener, ipv4Only bool, ifs []ifAddr, defaults []netip.Addr) (addrs, dropped []string) {
	if ln == nil {
		return nil, nil
	}
	return advertisedFromAddr(cfg, ln.Addr().(*net.TCPAddr), ipv4Only, ifs, defaults)
}
