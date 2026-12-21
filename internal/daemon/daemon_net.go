package daemon

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"strings"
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
