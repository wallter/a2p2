//go:build linux

package daemon

import (
	"bufio"
	"encoding/hex"
	"io"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

// IPv6 address flags of /proc/net/if_inet6 (linux/if_addr.h).
const (
	ifaFTemporary  = 0x01
	ifaFDADFailed  = 0x08
	ifaFDeprecated = 0x20
	ifaFTentative  = 0x40
)

// addrFlags reads /proc/net/if_inet6 once.
func addrFlags() func(iface string, ip netip.Addr) v6Flags {
	f, err := os.Open("/proc/net/if_inet6")
	if err != nil {
		return func(string, netip.Addr) v6Flags { return v6Flags{} }
	}
	defer f.Close()
	m := parseIfInet6(f)
	return func(iface string, ip netip.Addr) v6Flags { return m[iface+" "+ip.String()] }
}

// parseIfInet6 reads lines of "addr ifindex prefixlen scope flags name".
func parseIfInet6(r io.Reader) map[string]v6Flags {
	m := map[string]v6Flags{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) < 6 || len(fs[0]) != 32 {
			continue
		}
		raw, err := hex.DecodeString(fs[0])
		if err != nil {
			continue
		}
		flags, err := strconv.ParseUint(fs[4], 16, 32)
		if err != nil {
			continue
		}
		ip := netip.AddrFrom16([16]byte(raw))
		m[fs[5]+" "+ip.String()] = v6Flags{temporary: flags&ifaFTemporary != 0,
			unusable: flags&(ifaFDADFailed|ifaFDeprecated|ifaFTentative) != 0}
	}
	return m
}
