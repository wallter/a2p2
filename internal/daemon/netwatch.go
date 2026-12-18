package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

type netWatch struct {
	snap  func() string
	now   func() time.Time
	after func(time.Duration) <-chan time.Time
	out   func(reason string)

	poll, settle, floor, slack time.Duration
}

const routeProbeCap = 16

var ignoredIfaces = []string{"awdl0", "llw0"}

func newNetWatch(o node.SchedOpts, out func(string), targets func() []netip.AddrPort) netWatch {
	o = o.Filled()
	snap := func() string { return fingerprint(targets(), probeRoute) }
	return netWatch{snap: snap, now: time.Now, after: o.After, out: out,
		poll: o.NetPoll, settle: o.NetSettle, floor: o.NetSignalFloor, slack: o.WakeSlack}
}

func churnless(a ifAddr) bool {
	return !a.Temporary && !a.IP.IsLinkLocalUnicast() && !slices.Contains(ignoredIfaces, a.Iface)
}

func ifaceFingerprint() string {
	var lines []string
	for _, a := range localAddrs() {
		if !churnless(a) {
			continue
		}
		lines = append(lines, fmt.Sprintf("%s %s %t", a.Iface, a.IP, a.Unusable))
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

func fingerprint(targets []netip.AddrPort, route func(netip.AddrPort) string) string {
	var lines []string
	seen := map[netip.Addr]bool{}
	for _, t := range targets {
		ip := t.Addr().Unmap()
		if seen[ip] || ip.IsLoopback() || ip.IsUnspecified() || len(seen) >= routeProbeCap {
			continue
		}
		seen[ip] = true
		lines = append(lines, "route "+ip.String()+" "+route(t))
	}
	slices.Sort(lines)
	return ifaceFingerprint() + "\n" + strings.Join(lines, "\n")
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

func (w netWatch) run(ctx context.Context) {
	stable := w.snap()
	last := w.now().Round(0)
	var lastOut time.Time
	want := ""
	for {
		select {
		case <-w.after(w.poll):
		case <-ctx.Done():
			return
		}
		t := w.now().Round(0)
		if t.Sub(last) > w.poll+w.slack {
			want = "wake"
		}
		if fp := w.snap(); fp != stable {
			fp, ok := w.settled(ctx, fp)
			if !ok {
				return
			}
			if fp != stable {
				stable = fp
				if want == "" {
					want = "network"
				}
			}
			t = w.now().Round(0)
		}
		last = t
		if want != "" && (lastOut.IsZero() || t.Sub(lastOut) >= w.floor) {
			w.out(want)
			lastOut, want = t, ""
		}
	}
}

func (w netWatch) settled(ctx context.Context, fp string) (string, bool) {
	for {
		select {
		case <-w.after(w.settle):
		case <-ctx.Done():
			return "", false
		}
		next := w.snap()
		if next == fp {
			return fp, true
		}
		fp = next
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
