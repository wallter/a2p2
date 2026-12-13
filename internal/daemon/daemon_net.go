package daemon

// The machine's own addresses: what it advertises, the local socket's
// path and its key.

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// uiReadTimeout bounds how long the page's server waits for a whole
// request, body included, so that a local program cannot hold its
// connections open by sending a body slowly. A variable for tests.
var uiReadTimeout = 30 * time.Second

func sockPath(home string) string { return filepath.Join(home, "sock") }

// newToken returns a fresh random key (the local key, localkey.go). It is
// never reused across starts.
func newToken() (string, error) {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

// advertised works out which addresses other nodes should dial; IPv4
// only for a decision recorded before IPv6 (DESIGN 11). An "advertise"
// entry the listener cannot serve (an IPv6 address under an IPv4-only
// decision or listener, an IPv4 one on an IPv6 listener) is left out and
// returned in dropped, with why.
func advertised(cfg Config, ln net.Listener, ipv4Only bool) (addrs, dropped []string) {
	if ln == nil {
		return nil, nil
	}
	tcp := ln.Addr().(*net.TCPAddr)
	if len(cfg.Advertise) > 0 {
		ip, _ := netip.AddrFromSlice(tcp.IP)
		ip = ip.Unmap()
		v4, v6 := !ip.IsUnspecified() && ip.Is4() || ipv4Only, !ip.IsUnspecified() && ip.Is6()
		for _, a := range cfg.Advertise {
			ap, err := netip.ParseAddrPort(a)
			switch {
			case !core.ValidAddr(a):
				// an https:// link URL from before D114, or a mistake
				dropped = append(dropped, a+" (not host:port)")
			case err == nil && v4 && ap.Addr().Unmap().Is6() && !ap.Addr().Is4In6():
				dropped = append(dropped, a+" (an IPv6 address; the listener takes IPv4 only)")
			case err == nil && v6 && ap.Addr().Unmap().Is4():
				dropped = append(dropped, a+" (an IPv4 address; the listener takes IPv6 only)")
			default:
				addrs = append(addrs, a)
			}
		}
		return addrs, dropped
	}
	port := fmt.Sprint(tcp.Port)
	if tcp.IP.IsLoopback() {
		return []string{net.JoinHostPort(tcp.IP.String(), port)}, nil
	}
	if !tcp.IP.IsUnspecified() {
		return []string{net.JoinHostPort(tcp.IP.String(), port)}, nil
	}
	// Unspecified: one dual-stack socket; IPv4 and global IPv6 addresses
	// (DESIGN 11).
	return advertisable(localAddrs(), tcp.Port, ipv4Only), nil
}

// ConfigWarnings are what status prints and the daemon logs about
// config.json: each key it does not read (a retired one says what to do
// instead).
func ConfigWarnings(home string) []string {
	_, warn, err := loadConfig(home)
	if err != nil {
		return warn
	}
	return warn
}
