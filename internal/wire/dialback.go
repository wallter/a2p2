package wire

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"time"
)

var (
	MaxDialBackBody int64 = 4 << 10

	// DialBackTimeout bounds one request's handshakes.
	DialBackTimeout = 3 * time.Second
)

var (
	dialBackRequestFields  = []string{"v", "addrs"}
	dialBackResponseFields = []string{"v", "reached", "not_tried", "saw"}
	dialBackRequestShape   = shape{"v": nil, "addrs": nil}
	dialBackResponseShape  = shape{"v": nil, "reached": nil, "not_tried": nil, "saw": nil}
)

type DialBackRequest struct {
	V     int      `json:"v"`
	Addrs []string `json:"addrs"`
}

type DialBackResponse struct {
	V        int      `json:"v"`
	Reached  []string `json:"reached,omitempty"`
	NotTried []string `json:"not_tried,omitempty"`
	Saw      string   `json:"saw,omitempty"`
}

func DecodeDialBackRequest(body []byte) (*DialBackRequest, *PullError) {
	var q DialBackRequest
	if !strictPull(body, dialBackRequestFields, dialBackRequestShape) || json.Unmarshal(body, &q) != nil {
		return nil, BadRequest("not strict json")
	}
	if q.V != PullVersion {
		return nil, BadRequest("v")
	}
	if len(q.Addrs) == 0 || len(q.Addrs) > MaxAddrs {
		return nil, BadRequest("addrs")
	}
	seen := map[netip.AddrPort]bool{}
	for _, a := range q.Addrs {
		ap, ok := LiteralAddr(a)
		if !ok || seen[ap] {
			return nil, BadRequest("addrs")
		}
		seen[ap] = true
	}
	return &q, nil
}

func DecodeDialBackResponse(body []byte, asked []string) (*DialBackResponse, error) {
	var r DialBackResponse
	if !strictPull(body, dialBackResponseFields, dialBackResponseShape) || json.Unmarshal(body, &r) != nil ||
		r.V != PullVersion || len(r.Reached)+len(r.NotTried) > len(asked) {
		return nil, errNotStrictResponse
	}
	for _, a := range append(slices.Clone(r.Reached), r.NotTried...) {
		if !slices.Contains(asked, a) {
			return nil, errNotStrictResponse
		}
	}
	for _, a := range r.NotTried {
		if slices.Contains(r.Reached, a) {
			return nil, errNotStrictResponse
		}
	}
	if r.Saw != "" {
		ip, err := netip.ParseAddr(r.Saw)
		if err != nil || ip.Zone() != "" || len(r.Saw) > MaxAddrBytes {
			return nil, errNotStrictResponse
		}
		r.Saw = ip.Unmap().String()
	}
	return &r, nil
}

func LiteralAddr(a string) (netip.AddrPort, bool) {
	if a == "" || len(a) > MaxAddrBytes {
		return netip.AddrPort{}, false
	}
	host, port, err := net.SplitHostPort(a)
	if err != nil {
		return netip.AddrPort{}, false
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" {
		return netip.AddrPort{}, false
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 || strconv.Itoa(p) != port {
		return netip.AddrPort{}, false
	}
	return netip.AddrPortFrom(ip.Unmap(), uint16(p)), true
}

// DialBackTransport asks a member to dial this machine's addresses.
type DialBackTransport interface {
	DialBack(ctx context.Context, peer string, addrs []string) (*DialBackResponse, error)
}

// Handshaker proves that addr is answered by the machine that holds key.
type Handshaker interface {
	Handshake(ctx context.Context, addr, key string) bool
}
