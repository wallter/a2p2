package daemon

import (
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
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
	if got := FamiliesText("0.0.0.0:7423"); !strings.Contains(got, "IPv4 and IPv6") || !strings.Contains(got, "For IPv4 only") {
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
}
