//go:build !linux && !darwin

package daemon

import "net/netip"

// addrFlags cannot tell temporary IPv6 addresses here (Windows and other
// systems): every global address counts as stable.
func addrFlags() func(iface string, ip netip.Addr) v6Flags {
	return func(string, netip.Addr) v6Flags { return v6Flags{} }
}
