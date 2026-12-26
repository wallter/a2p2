package node

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

const (
	NetworkOff = "off"

	NetworkOutbound = "outbound"

	NetworkOn = "on"
)

type Network struct {
	State  string
	Listen string

	IPv4Only bool

	Request string

	At time.Time

	Allowance string
}

func networkOf(q store.Request) Network {
	role := strings.Fields(q.Role)
	n := Network{State: q.Action, Listen: q.Name, Request: q.ID, At: q.DecidedAt, Allowance: q.Allowance}
	if n.State == NetworkOn {
		n.IPv4Only = !slices.Contains(role, roleIPv6)
	}

	// A home of a version before v0.19.0 can hold a decision for one of these,
	// which no longer exist: it opens nothing.
	if slices.ContainsFunc(role, func(w string) bool { return w == "proxy" || w == "link" || w == "link_only" }) {
		n.State = NetworkOff
	}
	if n.State != NetworkOutbound && n.State != NetworkOn {
		n = Network{State: NetworkOff, Request: q.ID, At: q.DecidedAt}
	}
	return n
}

func LoadNetwork(ctx context.Context, st *store.Store) (Network, error) {
	q, ok, err := st.LatestDecision(ctx, store.RequestNetwork)
	if err != nil || !ok {
		return Network{State: NetworkOff}, err
	}
	return networkOf(q), nil
}

const roleIPv6 = "ipv6"

func NetworkText(n Network) string {
	switch n.State {
	case NetworkOn:
		return "listen for other machines on " + n.Listen + listenScope(n) + ", and connect out to the machines in " +
			"this machine's rooms and to admin machines of joins"
	case NetworkOutbound:
		return "listen on no address; connect out only, to the machines in this machine's rooms and to " +
			"admin machines of joins"
	}
	return "listen on no address and connect to no machine: this machine only"
}

func listenScope(n Network) string {
	host, _, err := net.SplitHostPort(n.Listen)
	ip, perr := netip.ParseAddr(host)
	switch {
	case err != nil || perr != nil:
		return ""
	case n.IPv4Only && ip.Is4():
		return " (IPv4 only: this decision was recorded before a2p2 listened on IPv6; a2p2 net on again adds it)"
	case ip.IsUnspecified():
		return " (IPv4 and IPv6)"
	}
	return ""
}

func (s *Surface) SetNetwork(ctx context.Context, n Network) (Network, error) {
	switch n.State {
	case NetworkOff, NetworkOutbound:
		n.Listen = ""
	case NetworkOn:
		if err := CheckListen(n.Listen); err != nil {
			return Network{}, err
		}
	default:
		return Network{}, userErr("networking is off, outbound or on")
	}
	now := s.m.now()
	q := store.Request{ID: s.r.newID(), Kind: store.RequestNetwork, Action: n.State, Name: n.Listen,
		Created: now, DecidedAt: now}
	role := []string{}
	if n.State == NetworkOn {
		role = []string{roleIPv6}
	}
	q.Role = strings.Join(role, " ")
	if err := s.m.st.RecordDecision(ctx, q); err != nil {
		return Network{}, err
	}
	n.Request, n.IPv4Only, n.At = q.ID, false, time.UnixMilli(now.UnixMilli()).UTC()
	if s.onNet != nil {
		s.onNet(n)
	}
	return n, nil
}

func (s *Surface) dials() error {
	if s.net.State == NetworkOff {
		return codedErr(ErrorNetworkingOff, "networking is off on this machine, so it connects to no other machine; "+
			"a person can turn it on at a terminal: a2p2 net on (or a2p2 net on --outbound-only)")
	}
	return nil
}
