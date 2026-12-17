package peer

import (
	"errors"
	"net"
	"net/netip"
	"time"
)

const onLinkFast = 250 * time.Millisecond

func attachedNets() []netip.Prefix {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []netip.Prefix
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if p, ok := attachedPrefix(a); ok {
				out = append(out, p)
			}
		}
	}
	return out
}

func attachedPrefix(a net.Addr) (netip.Prefix, bool) {
	n, ok := a.(*net.IPNet)
	if !ok {
		return netip.Prefix{}, false
	}
	ip, ok := netip.AddrFromSlice(n.IP)
	if !ok {
		return netip.Prefix{}, false
	}
	ones, bits := n.Mask.Size()
	if bits == 0 || ones == 0 {
		return netip.Prefix{}, false
	}
	if ip.Is4In6() && bits == 128 {
		ones -= 96
	}
	ip = ip.Unmap()
	if ones <= 0 || ones > ip.BitLen() || ip.IsLinkLocalUnicast() {
		return netip.Prefix{}, false
	}
	return netip.PrefixFrom(ip, ones).Masked(), true
}

func noRouteOnLink(err error, host string, nets []netip.Prefix, took time.Duration) bool {
	if err == nil || !isNoRoute(err) || took >= onLinkFast {
		return false
	}
	var ip netip.Addr
	var oe *net.OpError
	if errors.As(err, &oe) {
		if ta, ok := oe.Addr.(*net.TCPAddr); ok {
			ip, _ = netip.AddrFromSlice(ta.IP)
			ip = ip.WithZone(ta.Zone)
		}
	}
	if !ip.IsValid() {
		ip, _ = netip.ParseAddr(host)
	}
	if !ip.IsValid() || ip.Unmap().IsLinkLocalUnicast() {
		return false
	}
	ip = ip.Unmap().WithZone("")
	for _, p := range nets {
		if p.Bits() > 0 && p.Contains(ip) {
			return true
		}
	}
	return false
}
