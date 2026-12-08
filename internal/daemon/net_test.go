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
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func TestAdvertisedAddressesAreIPv4AndGlobalIPv6WithoutLinkLocalOrNeedlessTemporaries(t *testing.T) {
	a := func(ip, iface string, temp, unusable bool) ifAddr {
		return ifAddr{IP: netip.MustParseAddr(ip), Iface: iface, Temporary: temp, Unusable: unusable}
	}
	got := chooseAdvertised([]ifAddr{
		a("127.0.0.1", "lo0", false, false),
		a("::1", "lo0", false, false),
		a("192.168.1.5", "en0", false, false),
		a("169.254.3.4", "en0", false, false),
		a("fe80::1", "en0", false, false),
		a("2001:db8:1::5", "en0", false, false),   // stable
		a("2001:db8:1::abcd", "en0", true, false), // temporary beside a stable one: left out
		a("2001:db8:1::dead", "en0", false, true), // deprecated: left out
		a("2001:db8:2::77", "en1", true, false),   // temporary, and en1 has no stable one: kept
		a("fd12:3456:789a::5", "en0", false, false),
	}, 7423)
	want := []string{"192.168.1.5:7423", "[2001:db8:1::5]:7423", "[2001:db8:2::77]:7423", "[fd12:3456:789a::5]:7423"}
	if !slices.Equal(got, want) {
		t.Fatalf("advertised %v\nwant %v", got, want)
	}
}

func TestAUniqueLocalAddressIsDialledOnlyFromTheSameSite(t *testing.T) {
	usable := usableFrom([]ifAddr{{IP: netip.MustParseAddr("fd12:3456:789a:1::5")}})
	for addr, want := range map[string]bool{
		"[fd12:3456:789a:2::9]:7423": true,  // same /48
		"[fd99:1::9]:7423":           false, // another site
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

// The peer listener on an unspecified host takes connections over IPv4
// and IPv6 on one socket.
func TestThePeerListenerOnAnUnspecifiedHostTakesIPv4AndIPv6(t *testing.T) {
	ln, err := net.Listen("tcp", "0.0.0.0:0") // as the daemon listens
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

// D88: a networking decision with port mapping that 0.6 or earlier
// recorded still listens, maps nothing and says so in status, keeping its
// IPv4-only scope; the record of mappings that version kept is removed
// at start without contacting a router. A new decision clears the notice,
// and the local API refuses a request for mapping instead of ignoring it.
func TestAStoredMapPortDecisionListensWithoutMappingAndSaysSo(t *testing.T) {
	m := newMachineWith(t, "a", nil)
	listen := m.ln.ln.Addr().String()
	m.stop()
	db, err := store.Open(filepath.Join(m.home, "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	err = db.RecordDecision(context.Background(), store.Request{ID: "earlier", Kind: store.RequestNetwork,
		Action: node.NetworkOn, Name: listen, Role: "map_port map_port_v2", Created: now, DecidedAt: now})
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(m.home, "portmap.json")
	if err := os.WriteFile(record, []byte(`{"mappings":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m.start()
	if _, err := os.Stat(record); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("portmap.json kept: %v", err)
	}
	st := call[localapi.Status](m, "status", localapi.Empty{})
	if st.Network.State != node.NetworkOn || st.Network.Applied != "" || !st.Network.MapPortRemoved || !st.Network.IPv4Only {
		t.Fatalf("status %+v", st.Network)
	}
	var res localapi.NetResp
	if err := m.c.Call(context.Background(), "net", localapi.NetReq{State: node.NetworkOn, Listen: listen, MapPort: true}, &res); err == nil ||
		!strings.Contains(err.Error(), "--map-port was removed") || !strings.Contains(err.Error(), "recipes/overlay-network.md") {
		t.Fatalf("map_port request: %v", err)
	}
	if after := call[localapi.Status](m, "status", localapi.Empty{}); after.Network != st.Network {
		t.Fatalf("the refused request changed the decision: %+v, was %+v", after.Network, st.Network)
	}
	st = m.decide(localapi.NetReq{State: node.NetworkOn, Listen: listen})
	if st.Network.MapPortRemoved || st.Network.IPv4Only {
		t.Fatalf("decided again %+v", st.Network)
	}
}

// An "advertise" entry the listener cannot serve under the recorded
// decision is not advertised, and is returned with why for net check.
func TestAConfiguredIPv6AddressIsNotAdvertisedUnderAnIPv4OnlyDecision(t *testing.T) {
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

func TestAnIPv4OnlyDecisionAdvertisesNoIPv6(t *testing.T) {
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
