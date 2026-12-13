package daemon

// The machine's own addresses: what it advertises, the link listener's
// rules, the local socket's path and its key.

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"strings"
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

// checkLinkAdvertise says why u cannot be advertised as this machine's link
// URL; the reason never holds the URL.
func checkLinkAdvertise(u string) error {
	_, err := core.ParseLinkURL(u)
	return err
}

// checkLinkListen says why addr cannot be the link listener's address:
// not host:port, or not loopback without link_listen_public.
func checkLinkListen(addr string, public bool) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		return errors.New("not host:port")
	}
	if public || linkLoopback(host) {
		return nil
	}
	return errors.New("not a loopback address, and link_listen_public is not true")
}

// linkLoopback says whether host is a loopback address or localhost.
func linkLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback()
}

// ConfigWarnings are what status prints and the daemon logs about
// config.json: each key it does not read (a retired one says what to do
// instead), and a link_listen open to a network in plain HTTP or not
// started, with why.
func ConfigWarnings(home string) []string {
	cfg, warn, err := loadConfig(home)
	if err != nil || cfg.LinkListen == "" {
		return warn
	}
	if err := checkLinkListen(cfg.LinkListen, cfg.LinkListenPublic); err != nil {
		return append(warn, "link_listen "+cfg.LinkListen+" is not served: "+err.Error())
	}
	host, _, _ := net.SplitHostPort(cfg.LinkListen)
	if !linkLoopback(host) {
		warn = append(warn, "link_listen "+cfg.LinkListen+" is not loopback (link_listen_public): room text, keys "+
			"and membership cross that network in plain HTTP, readable by anyone on it")
	}
	return warn
}
