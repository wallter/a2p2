package daemon

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

func newNetWatch(o node.SchedOpts, out func(string), targets func() []netip.AddrPort) netWatch {
	return newNetWatchFrom(o, out, targets, localAddrs)
}

type watchRun struct {
	elapsed time.Duration
	sigs    []string
	at      []time.Duration
}

func watch(t *testing.T, horizon time.Duration, script func(el time.Duration) (fp string, skew time.Duration)) *watchRun {
	t.Helper()
	r := &watchRun{}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := newNetWatch(node.SchedOpts{}, func(reason string) {
		r.sigs = append(r.sigs, reason)
		r.at = append(r.at, r.elapsed)
	}, nil)
	w.snap = func() netSnap { fp, _ := script(r.elapsed); return netSnap{ifaces: fp} }
	w.now = func() time.Time { _, skew := script(r.elapsed); return base.Add(r.elapsed + skew) }
	w.after = func(d time.Duration) <-chan time.Time {
		r.elapsed += d
		if r.elapsed > horizon {
			cancel()
		}
		c := make(chan time.Time, 1)
		c <- base
		return c
	}
	w.run(ctx)
	return r
}

func TestAFingerprintChangeIsReportedOnlyAfterItSettles(t *testing.T) {
	t.Parallel()
	r := watch(t, time.Minute, func(el time.Duration) (string, time.Duration) {
		if el >= 12*time.Second {
			return "vpn", 0
		}
		return "lan", 0
	})
	if !slices.Equal(r.sigs, []string{"network"}) {
		t.Fatalf("signals %v", r.sigs)
	}
	if r.at[0] < 12*time.Second+node.NetSettle {
		t.Fatalf("reported at %v, before the change had settled", r.at[0])
	}
	if r.at[0] > 12*time.Second+node.NetPoll+node.NetSettle {
		t.Fatalf("reported at %v, later than a poll and a settle after the change", r.at[0])
	}
}

func TestAChangeThatRevertsWhileSettlingIsNotReported(t *testing.T) {
	t.Parallel()
	r := watch(t, time.Minute, func(el time.Duration) (string, time.Duration) {
		if el >= 10*time.Second && el < 11*time.Second+500*time.Millisecond {
			return "blip", 0
		}
		return "lan", 0
	})
	if len(r.sigs) != 0 {
		t.Fatalf("signals %v", r.sigs)
	}
}

func TestSeveralChangesInOneSettleWindowAreOneSignal(t *testing.T) {
	t.Parallel()
	r := watch(t, time.Minute, func(el time.Duration) (string, time.Duration) {
		switch {
		case el < 10*time.Second:
			return "lan", 0
		case el < 11*time.Second:
			return "tun up", 0
		case el < 12*time.Second:
			return "tun routes", 0
		}
		return "tun done", 0
	})
	if len(r.sigs) != 1 {
		t.Fatalf("signals %v", r.sigs)
	}
}

func TestTwoSignalsAreNeverCloserThanTheFloor(t *testing.T) {
	t.Parallel()
	r := watch(t, 10*time.Minute, func(el time.Duration) (string, time.Duration) {
		return string(rune('a' + int(el/(8*time.Second))%2)), 0
	})
	if len(r.sigs) < 3 {
		t.Fatalf("only %d signals from a flapping link", len(r.sigs))
	}
	for i := 1; i < len(r.at); i++ {
		if g := r.at[i] - r.at[i-1]; g < node.NetSignalFloor {
			t.Fatalf("signals %v apart, the floor is %v", g, node.NetSignalFloor)
		}
	}
}

func TestAClockJumpOfHoursIsAWakeAndASmallJitterIsNot(t *testing.T) {
	t.Parallel()
	r := watch(t, 2*time.Minute, func(el time.Duration) (string, time.Duration) {
		switch {
		case el >= 60*time.Second:
			return "lan", 8 * time.Hour
		case el >= 20*time.Second:
			return "lan", 3 * time.Second
		}
		return "lan", 0
	})
	if !slices.Equal(r.sigs, []string{"wake"}) {
		t.Fatalf("signals %v", r.sigs)
	}
	if r.at[0] < 60*time.Second || r.at[0] > 60*time.Second+node.NetPoll {
		t.Fatalf("wake reported at %v", r.at[0])
	}
}

func TestLinkLocalAddressesTemporaryOnesAndMacOSPeerToPeerInterfacesDoNotCountAsAChange(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		a    ifAddr
		want bool
	}{
		{ifAddr{IP: netip.MustParseAddr("192.168.1.5"), Iface: "en0"}, true},
		{ifAddr{IP: netip.MustParseAddr("100.64.0.5"), Iface: "utun4"}, true},
		{ifAddr{IP: netip.MustParseAddr("169.254.10.1"), Iface: "en0"}, false},
		{ifAddr{IP: netip.MustParseAddr("fe80::1"), Iface: "en0"}, false},
		{ifAddr{IP: netip.MustParseAddr("2001:db8::1"), Iface: "en0", Temporary: true}, false},
		{ifAddr{IP: netip.MustParseAddr("2001:db8::2"), Iface: "awdl0"}, false},
		{ifAddr{IP: netip.MustParseAddr("10.0.0.2"), Iface: "llw0"}, false},
	} {
		if got := churnless(c.a); got != c.want {
			t.Errorf("%+v: %v, want %v", c.a, got, c.want)
		}
	}
}

func TestARouteProbeThatFailsIsAStateNotAnError(t *testing.T) {
	t.Parallel()
	var targets []netip.AddrPort
	for i := range 20 {
		targets = append(targets, netip.MustParseAddrPort(fmt.Sprintf("198.51.100.%d:7423", i+1)))
	}
	targets = append(targets, netip.MustParseAddrPort("198.51.100.1:9999"), netip.MustParseAddrPort("127.0.0.1:7423"))
	probed := map[netip.Addr]int{}
	route := func(t netip.AddrPort) string {
		probed[t.Addr()]++
		return "via 192.168.1.5"
	}
	up := fingerprint(targets, route)
	if len(probed) != routeProbeCap {
		t.Fatalf("%d addresses probed, the cap is %d", len(probed), routeProbeCap)
	}
	for ip, n := range probed {
		if n != 1 || ip.IsLoopback() {
			t.Fatalf("%v probed %d times", ip, n)
		}
	}
	down := fingerprint(targets, func(netip.AddrPort) string { return "error network is unreachable" })
	if !down.changedFrom(up) {
		t.Fatal("a route that stopped working did not change the fingerprint")
	}
	if again := fingerprint(targets, func(netip.AddrPort) string { return "via 192.168.1.5" }); !again.equal(up) {
		t.Fatal("the same routes gave another fingerprint")
	}
}

func TestProbingARouteSendsNothingAndNamesTheLocalAddressOrTheError(t *testing.T) {
	t.Parallel()
	got := probeRoute(netip.MustParseAddrPort("127.0.0.1:9"))
	if !strings.HasPrefix(got, "via 127.0.0.1") {
		t.Fatalf("route to loopback: %q", got)
	}
}

func TestANetworkSignalInsideTheFloorAfterAWakeIsDelayedNotDropped(t *testing.T) {
	t.Parallel()
	r := watch(t, 2*time.Minute, func(el time.Duration) (string, time.Duration) {
		skew := time.Duration(0)
		if el >= 20*time.Second {
			skew = 8 * time.Hour
		}
		if el >= 22*time.Second {
			return "vpn", skew
		}
		return "lan", skew
	})
	if !slices.Equal(r.sigs, []string{"wake", "network"}) {
		t.Fatalf("signals %v", r.sigs)
	}
	if g := r.at[1] - r.at[0]; g < node.NetSignalFloor || g > node.NetSignalFloor+node.NetPoll {
		t.Fatalf("the second signal came %v after the first, the floor is %v", g, node.NetSignalFloor)
	}
}

func TestAWakeDuringSettlingIsNotLost(t *testing.T) {
	t.Parallel()
	r := watch(t, 2*time.Minute, func(el time.Duration) (string, time.Duration) {
		skew := time.Duration(0)
		if el >= 31*time.Second {
			skew = 8 * time.Hour
		}
		if el >= 30*time.Second {
			return string(rune('a' + int(el/time.Second)%2)), skew
		}
		return "lan", skew
	})
	if !slices.Contains(r.sigs, "wake") {
		t.Fatalf("signals %v", r.sigs)
	}
}

func TestAFlappingFingerprintCannotHoldASignalBackForeverAndSettlingIsBounded(t *testing.T) {
	t.Parallel()
	r := watch(t, 2*time.Minute, func(el time.Duration) (string, time.Duration) {
		if el >= 12*time.Second {
			return fmt.Sprint(el / time.Second), 0
		}
		return "lan", 0
	})
	if len(r.sigs) == 0 || r.at[0] > 12*time.Second+node.NetPoll+6*node.NetSettle {
		t.Fatalf("signals %v at %v", r.sigs, r.at)
	}
}

func TestAClockSetBackDoesNotHoldASignalBehindTheFloor(t *testing.T) {
	t.Parallel()
	r := watch(t, 3*time.Minute, func(el time.Duration) (string, time.Duration) {
		skew := time.Duration(0)
		if el >= 31*time.Second {
			skew = -time.Hour
		}
		if el >= 40*time.Second {
			return "vpn", skew
		}
		if el >= 20*time.Second {
			return "wifi", 0
		}
		return "lan", 0
	})
	if len(r.sigs) < 2 || r.at[len(r.at)-1] > 60*time.Second {
		t.Fatalf("signals %v at %v", r.sigs, r.at)
	}
}

func TestAMemberAdvertisingAnotherAddressOnAnotherExistingRouteDoesNotSignalButAPeerRecoveringDoes(t *testing.T) {
	t.Parallel()
	lan, tun := "via 192.168.1.5", "via 100.64.0.7"
	routeOf := func(m map[string]string) func(netip.AddrPort) string {
		return func(t netip.AddrPort) string { return m[t.Addr().String()] }
	}
	targets := func(ips ...string) []netip.AddrPort {
		var out []netip.AddrPort
		for _, ip := range ips {
			out = append(out, netip.MustParseAddrPort(ip+":7423"))
		}
		return out
	}
	known := map[string]string{"198.51.100.1": lan, "198.51.100.2": tun}
	before := fingerprint(targets("198.51.100.1", "198.51.100.2"), routeOf(known))
	added := map[string]string{"198.51.100.1": lan, "198.51.100.2": tun, "198.51.100.9": tun}
	after := fingerprint(targets("198.51.100.1", "198.51.100.2", "198.51.100.9"), routeOf(added))
	if after.changedFrom(before) {
		t.Fatal("an address another member advertised on an existing route gave a signal")
	}
	gone := fingerprint(targets("198.51.100.2"), routeOf(known))
	if gone.changedFrom(before) {
		t.Fatal("a destination that vanished gave a signal")
	}
	down := map[string]string{"198.51.100.1": "error network is unreachable", "198.51.100.2": lan, "198.51.100.3": "error network is unreachable"}
	was := fingerprint(targets("198.51.100.1", "198.51.100.2", "198.51.100.3"), routeOf(down))
	down["198.51.100.1"] = lan
	now := fingerprint(targets("198.51.100.1", "198.51.100.2", "198.51.100.3"), routeOf(down))
	if !now.changedFrom(was) {
		t.Fatal("one peer recovering while the set of results stayed the same gave no signal")
	}
	moved := map[string]string{"198.51.100.1": tun, "198.51.100.2": tun}
	if !fingerprint(targets("198.51.100.1", "198.51.100.2"), routeOf(moved)).changedFrom(before) {
		t.Fatal("a route that moved to a tunnel gave no signal")
	}
}

func TestTheProbeSetIsChosenInAddressOrderNotInTheOrderTheBookGaveThem(t *testing.T) {
	t.Parallel()
	var targets []netip.AddrPort
	for i := range 20 {
		targets = append(targets, netip.MustParseAddrPort(fmt.Sprintf("198.51.100.%d:7423", i+1)))
	}
	probed := func(ts []netip.AddrPort) []string {
		var got []string
		fingerprint(ts, func(t netip.AddrPort) string { got = append(got, t.Addr().String()); return "via x" })
		slices.Sort(got)
		return got
	}
	rev := slices.Clone(targets)
	slices.Reverse(rev)
	if !slices.Equal(probed(targets), probed(rev)) {
		t.Fatal("the probed destinations depend on the book's order")
	}
}
