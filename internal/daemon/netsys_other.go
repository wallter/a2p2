//go:build !linux && !darwin

package daemon

import "net/netip"

func addrFlags() func(iface string, ip netip.Addr) v6Flags {
	return func(string, netip.Addr) v6Flags { return v6Flags{} }
}
