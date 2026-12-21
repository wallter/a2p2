package daemon

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

var uiReadTimeout = 30 * time.Second

func sockPath(home string) string {
	p := filepath.Join(home, "sock")
	if strings.HasPrefix(p, "@") {
		return "." + string(filepath.Separator) + p
	}
	return p
}

func newToken() (string, error) {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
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

func advertisedFromAddr(cfg Config, tcp *net.TCPAddr, ipv4Only bool, ifs []ifAddr, defaults []netip.Addr) (addrs, dropped []string) {
	if tcp == nil {
		return nil, nil
	}
	if len(cfg.Advertise) > 0 {
		ip, _ := netip.AddrFromSlice(tcp.IP)
		ip = ip.Unmap()
		v4, v6 := !ip.IsUnspecified() && ip.Is4() || ipv4Only, !ip.IsUnspecified() && ip.Is6()
		for _, a := range cfg.Advertise {
			ap, err := netip.ParseAddrPort(a)
			switch {
			case !core.ValidAddr(a):

				dropped = append(dropped, a+" (not host:port)")
			case err == nil && v4 && ap.Addr().Unmap().Is6() && !ap.Addr().Is4In6():
				dropped = append(dropped, a+" (an IPv6 address; the listener takes IPv4 only)")
			case err == nil && v6 && ap.Addr().Unmap().Is4():
				dropped = append(dropped, a+" (an IPv4 address; the listener takes IPv6 only)")
			default:
				addrs = append(addrs, a)
			}
		}
	} else if tcp.IP.IsLoopback() || !tcp.IP.IsUnspecified() {
		addrs = []string{net.JoinHostPort(tcp.IP.String(), fmt.Sprint(tcp.Port))}
	} else {
		addrs = advertisableWith(ifs, tcp.Port, ipv4Only, defaults)
	}
	if len(addrs) > node.MaxAddrs {
		for _, a := range addrs[node.MaxAddrs:] {
			dropped = append(dropped, a+" (past the 8-address limit)")
		}
		addrs = addrs[:node.MaxAddrs]
	}
	return addrs, dropped
}

const advertisedTTL = 5 * time.Second

type liveAdvertised struct {
	cfg      Config
	tcp      *net.TCPAddr
	ipv4Only bool
	ifs      func() []ifAddr
	defaults func() []netip.Addr
	ttl      time.Duration
	now      func() time.Time

	mu      sync.Mutex
	at      time.Time
	valid   bool
	addrs   []string
	dropped []string
}

func newLiveAdvertised(cfg Config, tcp *net.TCPAddr, ipv4Only bool, ifs func() []ifAddr, defaults func() []netip.Addr) *liveAdvertised {
	if ifs == nil {
		ifs = localAddrs
	}
	if defaults == nil {
		defaults = defaultSourceAddrs
	}
	return &liveAdvertised{
		cfg:      cfg,
		tcp:      tcp,
		ipv4Only: ipv4Only,
		ifs:      ifs,
		defaults: defaults,
		ttl:      advertisedTTL,
		now:      time.Now,
	}
}

func (l *liveAdvertised) get() (addrs, dropped []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.tcp == nil {
		return nil, nil
	}
	if !l.valid || l.now().Sub(l.at) >= l.ttl {
		if len(l.cfg.Advertise) > 0 || l.tcp.IP.IsLoopback() || !l.tcp.IP.IsUnspecified() {
			l.addrs, l.dropped = advertisedFromAddr(l.cfg, l.tcp, l.ipv4Only, nil, nil)
		} else {
			l.addrs, l.dropped = advertisedFromAddr(l.cfg, l.tcp, l.ipv4Only, l.ifs(), l.defaults())
		}
		l.at = l.now()
		l.valid = true
	}
	return slices.Clone(l.addrs), slices.Clone(l.dropped)
}

func (l *liveAdvertised) disable() {
	l.mu.Lock()
	l.tcp = nil
	l.addrs = nil
	l.dropped = nil
	l.valid = false
	l.mu.Unlock()
}

func (l *liveAdvertised) addrsFn() []string {
	a, _ := l.get()
	return a
}

func (l *liveAdvertised) notAdvertisedFn() []string {
	_, d := l.get()
	return d
}

func (l *liveAdvertised) invalidate() {
	l.mu.Lock()
	l.valid = false
	l.mu.Unlock()
}
