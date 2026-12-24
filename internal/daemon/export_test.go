package daemon

import "net/netip"

// Shorthands only tests use.

func chooseAdvertised(addrs []ifAddr, port int) []string {
	return chooseAdvertisedWith(addrs, port, nil)
}

func fingerprint(targets []netip.AddrPort, route func(netip.AddrPort) string) netSnap {
	return fingerprintWith(targets, route, localAddrs)
}
