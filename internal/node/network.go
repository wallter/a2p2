package node

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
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
	// MapPort: with on, the router is asked to forward the listening port
	// (a2p2 net on --map-port; DESIGN 11). Recorded in the decision's role
	// as "map_port", with "map_port_v2" from this version on.
	MapPort bool
	// MapPortEarlier: a decision with map_port that an earlier version
	// recorded (its role lacks "map_port_v2"). It is not applied: that
	// person agreed under the earlier text and code (D68), so nothing is
	// mapped until a person decides again; status and net on say so.
	MapPortEarlier bool
	// IPv4Only: with on, a decision recorded before IPv6 was part of one
	// (its role lacks "ipv6"). Its listener and addresses stay IPv4 until
	// the person decides again (DESIGN 11).
	IPv4Only bool
	// Proxy is the HTTP proxy peer dials go through (D80), http://host:port
	// without credentials, which never enter a decision; NoProxy the hosts
	// dialled directly (NO_PROXY's form). Only with outbound.
	Proxy   string
	NoProxy string
	// Link: members' link URLs a person gave may be dialled when every
	// pinned address of the member fails (D81); LinkOnly: only they are.
	// Only with outbound.
	Link     bool
	LinkOnly bool
	// Request is the decision's id in requests; empty when none was ever
	// taken (networking is then off).
	Request string
	// At is when the decision was recorded.
	At time.Time
}

// netExtra is what a networking decision records beyond its state and
// listen address: the proxy and its NO_PROXY list, as JSON in the
// request's draft column (no new column, D80).
type netExtra struct {
	Proxy   string `json:"proxy,omitempty"`
	NoProxy string `json:"no_proxy,omitempty"`
}

// networkOf reads a recorded networking decision.
func networkOf(q store.Request) Network {
	role := strings.Fields(q.Role)
	n := Network{State: q.Action, Listen: q.Name, Request: q.ID, At: q.DecidedAt}
	switch n.State {
	case NetworkOn:
		mapPort := slices.Contains(role, roleMapPort)
		n.MapPort = mapPort && slices.Contains(role, roleMapPortV2)
		n.MapPortEarlier = mapPort && !n.MapPort
		n.IPv4Only = !slices.Contains(role, roleIPv6)
	case NetworkOutbound:
		n.Link = slices.Contains(role, roleLink)
		n.LinkOnly = n.Link && slices.Contains(role, roleLinkOnly)
		var x netExtra
		if slices.Contains(role, roleProxy) && json.Unmarshal([]byte(q.Draft), &x) == nil && CheckProxyURL(x.Proxy) == nil {
			n.Proxy, n.NoProxy = x.Proxy, x.NoProxy
		}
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

// The words of a networking decision's role: roleMapPort asks for port
// mapping, and roleMapPortV2 marks it as decided under this version's
// text and checks (an earlier version wrote roleMapPort alone; it reads
// the new word as nothing); roleIPv6 marks a decision taken knowing that a wildcard
// listener also takes IPv6 (every on decision from this version).
const (
	roleMapPort   = "map_port"
	roleMapPortV2 = "map_port_v2"
	roleIPv6      = "ipv6"
	// roleProxy: peer dials go through the proxy the decision's draft
	// names (D80); roleLink and roleLinkOnly: the inspectable link (D81).
	roleProxy    = "proxy"
	roleLink     = "link"
	roleLinkOnly = "link_only"
)

// CheckProxyURL says why u cannot be a decision's proxy: only
// http://host[:port], without credentials (they go to the
// proxy-credentials file), path, query or fragment. The error never
// quotes u.
func CheckProxyURL(u string) error {
	low := strings.ToLower(u)
	switch {
	case strings.HasPrefix(low, "https://"):
		return userErr("TLS to the proxy is not supported; name its http:// port or a local helper")
	case strings.HasPrefix(low, "socks"):
		return userErr("SOCKS proxies are not supported; name an http:// proxy or a local helper")
	}
	p, err := url.Parse(u)
	if err != nil || p.Scheme != "http" || p.Hostname() == "" || p.Opaque != "" || (p.Path != "" && p.Path != "/") ||
		p.RawQuery != "" || p.Fragment != "" || p.ForceQuery || strings.ContainsAny(u, " \t\r\n") {
		return userErr("the proxy is http://host:port")
	}
	if p.User != nil {
		return userErr("the proxy's credentials are not part of the decision: give them apart (proxy_credentials)")
	}
	if port := p.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return userErr("the proxy's port is 1 to 65535")
		}
	}
	return nil
}

// LinkText is what a person is told before turning the inspectable link
// on (D81).
const LinkText = "With --link, this machine also connects to members' HTTPS addresses that a person gave (in an " +
	"invite accepted here, after a2p2 named the address and the person typed yes, or in link_peers in config.json), " +
	"for a member all of whose direct addresses fail. That traffic is ordinary HTTPS that the network's operator, " +
	"or the hosting platform in front of the member, can read and keep: room text, membership, keys and addresses. " +
	"They cannot forge, change or replay a message, since each is signed with the sender's machine key. While a " +
	"member is reached this way, an alert says so."

// LinkOnlyText is added for --link-only.
const LinkOnlyText = "With --link-only, a member with an HTTPS address a person gave is reached only there: its " +
	"direct addresses are not tried."

// ProxyText describes a proxy for the person deciding: host and port,
// whether it has credentials (never them) and what is dialled directly.
func ProxyText(proxy, noProxy string, credentials bool) string {
	host := proxy
	if p, err := url.Parse(proxy); err == nil {
		host = p.Host
		if p.Port() == "" {
			host = net.JoinHostPort(p.Hostname(), "80")
		}
	}
	cred := "without credentials"
	if credentials {
		cred = "with credentials, kept in proxy-credentials in the state directory and never shown"
	}
	direct := "none"
	if strings.TrimSpace(noProxy) != "" {
		direct = noProxy
	}
	return "Connections to members and admin machines go through the HTTP proxy at " + host + " (" + cred + "), with " +
		"CONNECT. The pinned TLS runs inside it, so the proxy learns which addresses this machine reaches, when and " +
		"how much, and nothing of what is said; with --link, HTTPS to members' addresses goes through it too, and " +
		"the proxy may read that. Dialled directly (NO_PROXY): " + direct + "."
}

// MapPortText is what a person is told before deciding on port mapping.
const MapPortText = "This machine will also ask the router of this network to forward the listening port to it " +
	"(PCP, NAT-PMP or UPnP), which opens that port on the router to the whole internet. Anyone can then connect; " +
	"only room members get anything from it, since every connection must prove a member's key first. The mapping " +
	"is renewed while networking is on and removed by a2p2 net off or a2p2 stop. After a crash it stays until " +
	"the next start removes it or the router lets it lapse: a2p2 asks for 2 hours, but a router may keep it " +
	"longer, and one that grants only permanent mappings keeps it until it is removed. The router's answers " +
	"are not authenticated, so another device on this network can answer in its place."

// MapPortEarlierText is what status and net on say of a decision with
// port mapping that an earlier version recorded (Network.MapPortEarlier).
const MapPortEarlierText = "not mapped: port mapping was turned on by an earlier version of a2p2, and this " +
	"version asks again before it maps, since the router's answers are checked differently now; " +
	"run a2p2 net on --map-port at a terminal to turn it on again, or a2p2 net on to keep it off"

// NetworkText says exactly what choosing n does, for the person deciding.
func NetworkText(n Network) string {
	switch n.State {
	case NetworkOn:
		s := "listen for other machines on " + n.Listen + listenScope(n) + ", and connect out to the machines in this " +
			"machine's rooms and to admin machines of joins"
		if n.MapPort {
			s += "; and ask the router to forward the listening port from the internet"
		}
		return s
	case NetworkOutbound:
		s := "listen on no address; connect out only, to the machines in this machine's rooms and to " +
			"admin machines of joins"
		if n.Proxy != "" {
			s += "; through the HTTP proxy " + n.Proxy
			if n.NoProxy != "" {
				s += " except " + n.NoProxy
			}
		}
		switch {
		case n.LinkOnly:
			s += "; to a member with an HTTPS address a person gave, only there, readable by the network's operator"
		case n.Link:
			s += "; to a member's HTTPS address a person gave when its direct addresses fail, readable by the " +
				"network's operator"
		}
		return s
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
//
// credentials are the proxy's user information (user:password), kept out
// of the decision: they go to SaveProxyCredentials (the daemon's
// proxy-credentials file), which is emptied by a decision without a proxy.
func (s *Surface) SetNetwork(ctx context.Context, n Network, credentials string) (Network, error) {
	n.LinkOnly = n.LinkOnly && n.Link
	if n.State != NetworkOutbound && (n.Proxy != "" || n.NoProxy != "" || n.Link) {
		return Network{}, userErr("a proxy and the link are only for a machine that connects out only, since a " +
			"machine that listens answers members at their own addresses: a2p2 net on --outbound-only")
	}
	if n.Proxy == "" && (n.NoProxy != "" || credentials != "") {
		return Network{}, userErr("NO_PROXY and proxy credentials need a proxy")
	}
	if n.Proxy != "" {
		if err := CheckProxyURL(n.Proxy); err != nil {
			return Network{}, err
		}
		if strings.ContainsAny(n.NoProxy, "\r\n\x00") || len(n.NoProxy) > 4096 {
			return Network{}, userErr("NO_PROXY is one line of at most 4096 bytes")
		}
	}
	if strings.ContainsAny(credentials, "\r\n\x00") || len(credentials) > 1024 {
		return Network{}, userErr("the proxy's credentials are one line of at most 1024 bytes")
	}
	switch n.State {
	case NetworkOff, NetworkOutbound:
		if n.MapPort {
			return Network{}, userErr("port mapping needs networking on with a listener: a2p2 net on --map-port")
		}
		n.Listen = ""
	case NetworkOn:
		host, port, err := net.SplitHostPort(n.Listen)
		if err != nil || port == "" || strings.ContainsAny(host, " /") {
			return Network{}, userErr("listen on host:port, for example 0.0.0.0:7423")
		}
	default:
		return Network{}, userErr("networking is off, outbound or on")
	}
	now := s.m.now()
	q := store.Request{ID: s.r.newID(), Kind: store.RequestNetwork, Action: n.State, Name: n.Listen,
		Created: now, DecidedAt: now}
	var role []string
	switch {
	case n.State == NetworkOn:
		role = []string{roleIPv6}
		if n.MapPort {
			role = append(role, roleMapPort, roleMapPortV2)
		}
	case n.State == NetworkOutbound:
		if n.Proxy != "" {
			role = append(role, roleProxy)
			b, _ := json.Marshal(netExtra{Proxy: n.Proxy, NoProxy: n.NoProxy})
			q.Draft = string(b)
		}
		if n.Link {
			role = append(role, roleLink)
		}
		if n.LinkOnly {
			role = append(role, roleLinkOnly)
		}
	}
	q.Role = strings.Join(role, " ")
	// The credentials first: a decision naming a proxy must find them when
	// it is applied. One without a proxy removes them.
	if s.saveCreds != nil {
		if err := s.saveCreds(q.ID, credentials); err != nil {
			return Network{}, err
		}
	} else if credentials != "" {
		return Network{}, userErr("this machine cannot keep proxy credentials")
	}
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
