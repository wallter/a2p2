package peer

import (
	"net"
	"net/netip"
	"slices"
	"testing"
)

// The tests of dialling give their own networks. This one reads those of the
// computer, which decide whether an address counts as on a link.
func TestTheNetworksReadFromThisComputerAreItsAttachedOnes(t *testing.T) {
	t.Parallel()
	nets := attachedNets()
	for _, p := range nets {
		if p != p.Masked() || p.Bits() == 0 || p.Addr().IsLoopback() || p.Addr().IsLinkLocalUnicast() || p.Addr().Is4In6() {
			t.Errorf("not a masked attached network: %v", p)
		}
	}
	ifs, err := net.Interfaces()
	if err != nil {
		t.Skip(err)
	}
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(n.IP)
			ip = ip.Unmap()
			if ones, _ := n.Mask.Size(); !ok || !ip.Is4() || ip.IsLinkLocalUnicast() || ones == 0 {
				continue
			}
			if !slices.ContainsFunc(nets, func(p netip.Prefix) bool { return p.Contains(ip) }) {
				t.Errorf("%s of %s is in no network of %v", ip, ifc.Name, nets)
			}
		}
	}
}
