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
