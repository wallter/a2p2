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

// The three networking states of a machine (N1). A person chooses one;
// the daemon applies it as soon as it is recorded.
const (
	// NetworkOff: no listener, no scheduler, no join polling, no dialling.
	NetworkOff = "off"
	// NetworkOutbound: no listener; the scheduler pulls from the machines
	// in this machine's rooms and joins poll their admin machine.
	NetworkOutbound = "outbound"
	// NetworkOn: outbound, and a listener other machines dial.
	NetworkOn = "on"
)

// Network is a machine's networking decision as recorded.
type Network struct {
	State  string // off, outbound or on
	Listen string // the address listened on, when on
	// IPv4Only: with on, a decision recorded before IPv6 was part of one
	// (its role lacks "ipv6"). Its listener and addresses stay IPv4 until
	// the person decides again (DESIGN 11).
	IPv4Only bool
	// Request is the decision's id in requests; empty when none was ever
	// taken (networking is then off).
	Request string
	// At is when the decision was recorded.
	At time.Time
	// Allowance is the setup permission it was decided under (D98), empty
	// for a person's own: the daemon then listens on Listen and nowhere
	// else, since that is all the person was shown.
	Allowance string
}

// networkOf reads a recorded networking decision.
func networkOf(q store.Request) Network {
	role := strings.Fields(q.Role)
	n := Network{State: q.Action, Listen: q.Name, Request: q.ID, At: q.DecidedAt, Allowance: q.Allowance}
	if n.State == NetworkOn {
		n.IPv4Only = !slices.Contains(role, roleIPv6)
	}
	// A decision taken for the proxy or the link (D80, D81, removed in
	// D114) did not allow dialling directly: it is off until the person
	// decides again.
	if slices.ContainsFunc(role, func(w string) bool { return w == "proxy" || w == "link" || w == "link_only" }) {
		n.State = NetworkOff
	}
	if n.State != NetworkOutbound && n.State != NetworkOn {
		n = Network{State: NetworkOff, Request: q.ID, At: q.DecidedAt}
	}
	return n
}

// LoadNetwork reads the latest networking decision, by the order the
// decisions were recorded; with none, networking is off. Nothing else turns it on: not a config file, not an agent tool.
func LoadNetwork(ctx context.Context, st *store.Store) (Network, error) {
	q, ok, err := st.LatestDecision(ctx, store.RequestNetwork)
	if err != nil || !ok {
		return Network{State: NetworkOff}, err
	}
	return networkOf(q), nil
}

// The words of a networking decision's role: roleIPv6 marks a decision
// taken knowing that a wildcard listener also takes IPv6 (every on
// decision since 0.5).
const roleIPv6 = "ipv6"

// NetworkText says exactly what choosing n does, for the person deciding.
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

// listenScope says which families a listener on n.Listen takes.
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

// SetNetwork records a person's networking decision. It is reached only
// from the local API's net call, which has the same authority as confirm:
// no agent tool or hook calls it. Once it is recorded the daemon applies
// it at once (OnNetwork), not depending on the caller.
func (s *Surface) SetNetwork(ctx context.Context, n Network) (Network, error) {
	switch n.State {
	case NetworkOff, NetworkOutbound:
		n.Listen = ""
	case NetworkOn:
		if err := checkListen(n.Listen); err != nil {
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
	n.Request, n.IPv4Only, n.At = q.ID, false, time.UnixMilli(now.UnixMilli()).UTC() // as stored
	if s.onNet != nil {
		s.onNet(n)
	}
	return n, nil
}

// Network is the networking state this run applies.
func (s *Surface) Network() Network { return s.net }

// dials refuses a call that would connect to another machine while
// networking is off.
func (s *Surface) dials() error {
	if s.net.State == NetworkOff {
		return codedErr(ErrorNetworkingOff, "networking is off on this machine, so it connects to no other machine; "+
			"a person can turn it on at a terminal: a2p2 net on (or a2p2 net on --outbound-only)")
	}
	return nil
}
