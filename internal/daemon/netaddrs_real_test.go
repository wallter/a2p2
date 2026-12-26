package daemon

import (
	"net"
	"net/netip"
	"slices"
	"testing"
)

// The other tests give their own interfaces. This one reads those of the
// computer: what is advertised to other machines comes from them.
func TestTheAddressesReadFromThisComputerAreTheOnesItAdvertises(t *testing.T) {
	t.Parallel()
	read := localAddrs()
	ifs, err := net.Interfaces()
	if err != nil {
		t.Skip(err)
	}
	var mine []netip.Addr
	for _, ifc := range ifs {
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(n.IP)
			if !ok || ifc.Flags&net.FlagUp == 0 {
				continue
			}
			ip = ip.Unmap()
			mine = append(mine, ip)
			if ip.Is4() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() &&
				!slices.ContainsFunc(read, func(x ifAddr) bool { return x.IP == ip && x.Iface == ifc.Name }) {
				t.Errorf("%s of %s was not read", ip, ifc.Name)
			}
		}
	}
	for _, hp := range chooseAdvertisedWith(read, 7443, defaultSourceAddrs()) {
		ap, err := netip.ParseAddrPort(hp)
		ip := ap.Addr()
		if err != nil || ap.Port() != 7443 || ip.IsLoopback() || ip.IsLinkLocalUnicast() || !slices.Contains(mine, ip) {
			t.Errorf("advertised %q, this computer has %v", hp, mine)
		}
	}
}
