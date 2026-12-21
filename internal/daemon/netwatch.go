package daemon

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

type netWatch struct {
	snap  func() netSnap
	now   func() time.Time
	after func(time.Duration) <-chan time.Time
	out   func(reason string)

	poll, settle, floor, slack time.Duration
}

const routeProbeCap = 16

var ignoredIfaces = []string{"awdl0", "llw0"}

func newNetWatch(o node.SchedOpts, out func(string), targets func() []netip.AddrPort) netWatch {
	return newNetWatchFrom(o, out, targets, localAddrs)
}

func newNetWatchFrom(o node.SchedOpts, out func(string), targets func() []netip.AddrPort, ifs func() []ifAddr) netWatch {
	o = o.Filled()
	if ifs == nil {
		ifs = localAddrs
	}
	snap := func() netSnap { return fingerprintWith(targets(), probeRoute, ifs) }
	return netWatch{snap: snap, now: time.Now, after: o.After, out: out,
		poll: o.NetPoll, settle: o.NetSettle, floor: o.NetSignalFloor, slack: o.WakeSlack}
}

func churnless(a ifAddr) bool {
	return !a.Temporary && !a.IP.IsLinkLocalUnicast() && !slices.Contains(ignoredIfaces, a.Iface)
}

func ifaceFingerprint(ifs func() []ifAddr) string {
	var lines []string
	for _, a := range ifs() {
		if !churnless(a) {
			continue
		}
		lines = append(lines, fmt.Sprintf("%s %s %t", a.Iface, a.IP, a.Unusable))
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

type netSnap struct {
	ifaces string
	routes map[netip.Addr]string
}

func (a netSnap) equal(b netSnap) bool {
	return a.ifaces == b.ifaces && maps.Equal(a.routes, b.routes)
}

func (a netSnap) changedFrom(old netSnap) bool {
	if a.ifaces != old.ifaces {
		return true
	}
	for ip, r := range a.routes {
		if was, ok := old.routes[ip]; ok && was != r {
			return true
		}
	}
	return false
}

func fingerprint(targets []netip.AddrPort, route func(netip.AddrPort) string) netSnap {
	return fingerprintWith(targets, route, localAddrs)
}

func fingerprintWith(targets []netip.AddrPort, route func(netip.AddrPort) string, ifs func() []ifAddr) netSnap {
	byIP := map[netip.Addr]netip.AddrPort{}
	for _, t := range targets {
		ip := t.Addr().Unmap()
		if !ip.IsLoopback() && !ip.IsUnspecified() {
			if old, ok := byIP[ip]; !ok || t.Port() < old.Port() {
				byIP[ip] = t
			}
		}
	}
	ips := make([]netip.Addr, 0, len(byIP))
	for ip := range byIP {
		ips = append(ips, ip)
	}
	slices.SortFunc(ips, netip.Addr.Compare)
	routes := map[netip.Addr]string{}
	for _, ip := range ips[:min(len(ips), routeProbeCap)] {
		routes[ip] = route(byIP[ip])
	}
	return netSnap{ifaces: ifaceFingerprint(ifs), routes: routes}
}

func probeRoute(t netip.AddrPort) string {
	c, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(t))
	if err != nil {
		var errno syscall.Errno
		if errors.As(err, &errno) {
			return "error " + errno.Error()
		}
		return "error"
	}
	defer c.Close()
	if la, ok := c.LocalAddr().(*net.UDPAddr); ok {
		return "via " + la.IP.String()
	}
	return "via"
}

const netSettleRounds = 5

type watchState struct {
	stable        netSnap
	last, lastOut time.Time
	want          string
}

func (w netWatch) run(ctx context.Context) {
	st := &watchState{stable: w.snap(), last: w.now().Round(0)}
	for {
		if !w.wait(ctx, w.poll) {
			return
		}
		fp := w.observe(st, w.poll)
		if !fp.changedFrom(st.stable) {
			st.stable = fp
			continue
		}
		for range netSettleRounds {
			if !w.wait(ctx, w.settle) {
				return
			}
			next := w.observe(st, w.settle)
			if next.equal(fp) {
				break
			}
			fp = next
		}
		if fp.changedFrom(st.stable) {
			if st.want == "" {
				st.want = "network"
			}
		}
		st.stable = fp
		w.flush(st, st.last)
	}
}

func (w netWatch) wait(ctx context.Context, d time.Duration) bool {
	select {
	case <-w.after(d):
		return true
	case <-ctx.Done():
		return false
	}
}

func (w netWatch) observe(st *watchState, waited time.Duration) netSnap {
	t := w.now().Round(0)
	if t.Sub(st.last) > waited+w.slack {
		st.want = "wake"
	}
	st.last = t
	w.flush(st, t)
	return w.snap()
}

func (w netWatch) flush(st *watchState, t time.Time) {
	if e := t.Sub(st.lastOut); st.want != "" && (st.lastOut.IsZero() || e < 0 || e >= w.floor) {
		w.out(st.want)
		st.lastOut, st.want = t, ""
	}
}

func memberTargets(rooms *node.Rooms, book *node.AddrBook) []netip.AddrPort {
	var out []netip.AddrPort
	for _, m := range rooms.OtherMembers() {
		for _, a := range book.Addrs(m) {
			if ap, err := netip.ParseAddrPort(a); err == nil {
				out = append(out, ap)
			}
		}
	}
	return out
}
