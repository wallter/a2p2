package addrbook

import "github.com/wallter/a2p2/internal/wire"

const (
	FamilyIPv4 = "IPv4"
	FamilyIPv6 = "IPv6"
)

func Family(addr string) string {
	ap, ok := wire.LiteralAddr(addr)
	switch {
	case !ok:
		return ""
	case ap.Addr().Is4():
		return FamilyIPv4
	}
	return FamilyIPv6
}
