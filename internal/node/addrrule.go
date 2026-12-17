package node

import (
	"context"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"github.com/wallter/a2p2/internal/core"
)

var (
	thisNetwork = netip.MustParsePrefix("0.0.0.0/8")
	broadcast4  = netip.AddrFrom4([4]byte{255, 255, 255, 255})
	nat64       = netip.MustParsePrefix("64:ff9b::/96")
	nat64Local  = netip.MustParsePrefix("64:ff9b:1::/48")
	sixToFour   = netip.MustParsePrefix("2002::/16")
	v4Compat    = netip.MustParsePrefix("::/96")
	v4Trans     = netip.MustParsePrefix("::ffff:0:0:0/96")
)

func RemoteAddrOK(addr string) bool { return AddrRefusal(addr) == "" }

func AddrRefusal(addr string) string {
	if !core.ValidAddr(addr) {
		return "not host:port"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "not host:port"
	}
	if p, err := strconv.Atoi(port); err != nil || !remotePortOK(p) {
		return "a port below 1024 other than 443"
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return IPRefusal(ip)
	}
	if !remoteNameOK(host) {
		return "localhost, or a name that reads as a number"
	}
	return ""
}

func remotePortOK(p int) bool { return p == 443 || p >= 1024 && p <= 65535 }

func RemoteIPOK(ip netip.Addr) bool { return IPRefusal(ip) == "" }

func IPRefusal(ip netip.Addr) string {
	if ip.Zone() != "" {
		return "an address with a zone"
	}
	if !ip.IsValid() {
		return "not an address"
	}
	if ip.Is4In6() {
		ip = ip.Unmap()
	}
	switch {
	case ip.IsLoopback():
		return "a loopback address"
	case ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast():
		return "a link-local address"
	case ip.IsUnspecified(), thisNetwork.Contains(ip):
		return "an unspecified address"
	case ip == broadcast4, ip.IsMulticast(), ip.IsInterfaceLocalMulticast():
		return "a multicast or broadcast address"
	}
	if ip.Is6() {
		b := ip.As16()
		switch {
		case nat64.Contains(ip):
			if IPRefusal(netip.AddrFrom4([4]byte(b[12:16]))) != "" {
				return "a NAT64 address of an address not dialled"
			}
		case nat64Local.Contains(ip):
			return "a NAT64 address of a local prefix"
		case sixToFour.Contains(ip):
			if IPRefusal(netip.AddrFrom4([4]byte(b[2:6]))) != "" {
				return "a 6to4 address of an address not dialled"
			}
		case v4Compat.Contains(ip), v4Trans.Contains(ip):
			return "an IPv4-compatible or IPv4-translated address"
		}
	}
	return ""
}

func remoteNameOK(host string) bool {
	h := strings.ToLower(host)
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return false
	}
	last := h[strings.LastIndexByte(h, '.')+1:]
	if strings.HasPrefix(last, "0x") {
		return false
	}
	for _, c := range last {
		if c < '0' || c > '9' {
			return true
		}
	}
	return false
}

type Resolver func(ctx context.Context, host string) ([]netip.Addr, error)

func DefaultResolver(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

var ErrAddrRefused = &UserError{"an address another machine gave is not one this machine dials", ErrorNotAllowed}

const RefusedNameDetail = "the name gives no address this machine dials on another machine's word"

func DialTargets(ctx context.Context, addr string, given bool, resolve Resolver) ([]string, error) {
	if given {
		return []string{addr}, nil
	}
	if !RemoteAddrOK(addr) {
		return nil, ErrAddrRefused
	}
	host, port, _ := net.SplitHostPort(addr)
	if _, err := netip.ParseAddr(host); err == nil {
		return []string{addr}, nil
	}
	if resolve == nil {
		resolve = DefaultResolver
	}
	ips, err := resolve(ctx, host)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, ip := range ips {
		if RemoteIPOK(ip) && len(out) < MaxAddrs {
			out = append(out, net.JoinHostPort(ip.Unmap().String(), port))
		}
	}
	if len(out) == 0 {
		return nil, ErrAddrRefused
	}
	return out, nil
}
