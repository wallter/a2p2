package daemon

import (
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type ifAddr struct {
	IP    netip.Addr
	Iface string

	PointToPoint        bool
	Temporary, Unusable bool
}

var ula = netip.MustParsePrefix("fc00::/7")

var bridgePrefixes = []string{"docker", "br-", "virbr", "cni", "podman", "veth", "bridge", "vmnet"}

func isBridgeIface(name string) bool {
	low := strings.ToLower(name)
	for _, p := range bridgePrefixes {
		if strings.HasPrefix(low, p) {
			return true
		}
	}
	return false
}

func defaultSourceAddrs() []netip.Addr {
	var out []netip.Addr
	for _, dst := range []netip.AddrPort{
		netip.MustParseAddrPort("192.0.2.1:9"),
		netip.MustParseAddrPort("[2001:db8::1]:9"),
	} {
		c, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(dst))
		if err != nil {
			continue
		}
		if la, ok := c.LocalAddr().(*net.UDPAddr); ok {
			if ip, ok := netip.AddrFromSlice(la.IP); ok {
				ip = ip.Unmap()
				if ip.IsValid() && !ip.IsUnspecified() && !ip.IsLoopback() {
					out = append(out, ip)
				}
			}
		}
		c.Close()
	}
	return out
}

func addrRank(a ifAddr, ip netip.Addr, defaults []netip.Addr) int {
	switch {
	case slices.Contains(defaults, ip):
		return 0
	case a.PointToPoint:
		return 1
	case isBridgeIface(a.Iface):
		return 3
	default:
		return 2
	}
}

func chooseAdvertised(addrs []ifAddr, port int) []string {
	return chooseAdvertisedWith(addrs, port, nil)
}

func chooseAdvertisedWith(addrs []ifAddr, port int, defaults []netip.Addr) []string {
	stable := map[string]bool{}
	for _, a := range addrs {
		if a.IP.Is6() && !a.IP.Is4In6() && a.IP.IsGlobalUnicast() && !a.Temporary && !a.Unusable {
			stable[a.Iface] = true
		}
	}
	type candidate struct {
		hp     string
		family int // 0=v4, 1=v6Global, 2=v6Local
		rank   int
	}
	var cands []candidate
	byHP := map[string]int{}
	p := strconv.Itoa(port)
	for _, a := range addrs {
		ip := a.IP.Unmap()
		var hp string
		var family int // 0=v4, 1=v6Global, 2=v6Local
		switch {
		case !ip.IsValid(), ip.IsLoopback(), ip.IsUnspecified(), ip.IsLinkLocalUnicast(), ip.IsMulticast(), a.Unusable:
			continue
		case ip.Is4():
			hp = net.JoinHostPort(ip.String(), p)
		case !ip.IsGlobalUnicast(), ip.Zone() != "":
			continue
		case a.Temporary && stable[a.Iface]:
			continue
		case ula.Contains(ip):
			hp = net.JoinHostPort(ip.String(), p)
			family = 2
		default:
			hp = net.JoinHostPort(ip.String(), p)
			family = 1
		}
		r := addrRank(a, ip, defaults)
		if idx, ok := byHP[hp]; ok {
			if r < cands[idx].rank {
				cands[idx].rank = r
			}
			continue
		}
		byHP[hp] = len(cands)
		cands = append(cands, candidate{hp: hp, family: family, rank: r})
	}
	type rankBucket struct {
		v4, v6Global, v6Local []string
	}
	var buckets [4]rankBucket
	for _, c := range cands {
		switch c.family {
		case 0:
			buckets[c.rank].v4 = append(buckets[c.rank].v4, c.hp)
		case 1:
			buckets[c.rank].v6Global = append(buckets[c.rank].v6Global, c.hp)
		case 2:
			buckets[c.rank].v6Local = append(buckets[c.rank].v6Local, c.hp)
		}
	}
	var out []string
	for i := range buckets {
		v4 := buckets[i].v4
		v6 := append(buckets[i].v6Global, buckets[i].v6Local...)
		n := max(len(v4), len(v6))
		for j := range n {
			if j < len(v4) {
				out = append(out, v4[j])
			}
			if j < len(v6) {
				out = append(out, v6[j])
			}
		}
	}
	return out
}

func localAddrs() []ifAddr {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	flags := addrFlags()
	var out []ifAddr
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 {
			continue
		}
		as, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range as {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(ipn.IP)
			if !ok {
				continue
			}
			ip = ip.Unmap()
			x := ifAddr{IP: ip, Iface: ifc.Name, PointToPoint: ifc.Flags&net.FlagPointToPoint != 0}
			if ip.Is6() {
				f := flags(ifc.Name, ip)
				x.Temporary, x.Unusable = f.temporary, f.unusable
			}
			out = append(out, x)
		}
	}
	return out
}

type v6Flags struct{ temporary, unusable bool }

func sameSite48(a, b netip.Addr) bool {
	p, err := a.Prefix(48)
	return err == nil && p.Contains(b)
}

func FamiliesText(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	ip, perr := netip.ParseAddr(host)
	if err != nil || (perr != nil && host != "") {
		return ""
	}
	if host != "" && !ip.IsUnspecified() {
		if ip.Is4() {
			return "It listens on IPv4 only, at that one address."
		}
		return "It listens on IPv6 only, at that one address."
	}
	p, _ := strconv.Atoi(port)
	var v6 []string
	for _, a := range advertisable(localAddrs(), p, false) {
		if strings.HasPrefix(a, "[") {
			v6 = append(v6, a)
		}
	}
	s := "It listens on IPv4 and IPv6. "
	if len(v6) == 0 {
		s += "This machine has no global IPv6 address now, so it advertises none."
	} else {
		s += "It advertises these IPv6 addresses beside its IPv4 ones: " + strings.Join(v6, ", ") + "."
	}
	return s + " For IPv4 only, set listen to one IPv4 address of this machine, for example 192.168.1.5:" + port + "."
}

func advertisable(addrs []ifAddr, port int, ipv4Only bool) []string {
	return advertisableWith(addrs, port, ipv4Only, nil)
}

func advertisableWith(addrs []ifAddr, port int, ipv4Only bool, defaults []netip.Addr) []string {
	out := chooseAdvertisedWith(addrs, port, defaults)
	if ipv4Only {
		out = slices.DeleteFunc(out, func(a string) bool { return strings.HasPrefix(a, "[") })
	}
	return out
}

func liveUsable() func(addr string) bool {
	f, _ := liveUsableFrom(localAddrs)
	return f
}

func liveUsableFrom(ifs func() []ifAddr) (func(addr string) bool, func()) {
	if ifs == nil {
		ifs = localAddrs
	}
	var mu sync.Mutex
	var at time.Time
	var f func(string) bool
	usable := func(addr string) bool {
		mu.Lock()
		if f == nil || time.Since(at) > 30*time.Second {
			f, at = usableFrom(ifs()), time.Now()
		}
		g := f
		mu.Unlock()
		return g(addr)
	}
	invalidate := func() {
		mu.Lock()
		f = nil
		mu.Unlock()
	}
	return usable, invalidate
}

func usableFrom(local []ifAddr) func(addr string) bool {
	var sites []netip.Addr
	for _, a := range local {
		if a.IP.Is6() && ula.Contains(a.IP) {
			sites = append(sites, a.IP)
		}
	}
	return func(addr string) bool {
		ap, err := netip.ParseAddrPort(addr)
		if err != nil || !ula.Contains(ap.Addr()) {
			return true
		}
		for _, s := range sites {
			if sameSite48(s, ap.Addr()) {
				return true
			}
		}
		return false
	}
}
