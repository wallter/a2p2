// Whether this computer can reach each member of its rooms, at which address, and
// if not, why.

package node

import (
	"cmp"
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/wire"
)

const (
	maxProbes     = 64
	probeParallel = 8
)

type MemberCheck struct {
	Room      string           `json:"room"`
	RoomLabel string           `json:"room_label"`
	Node      string           `json:"node"`
	Name      string           `json:"name,omitempty"`
	Reached   bool             `json:"reached"`
	Addrs     []wire.AddrCheck `json:"addrs"`

	ConnectsIn *ConnectIn `json:"connects_in,omitempty"`

	// NoAnswer: none of its addresses answered this check; the text says what to do.
	NoAnswer *NoAnswer `json:"no_answer,omitempty"`
}

type NetCheck struct {
	State      string        `json:"state"`
	Listening  bool          `json:"listening"`
	Listen     string        `json:"listen,omitempty"`
	Fault      string        `json:"fault,omitempty"`
	Advertised []string      `json:"advertised"`
	Members    []MemberCheck `json:"members"`
	Reach      Reach         `json:"reach"`

	IPv4Only bool `json:"ipv4_only,omitempty"`

	NotAdvertised []string `json:"not_advertised,omitempty"`

	Forward string `json:"forward,omitempty"`
	Advice  string `json:"advice"`
}

func (s *Surface) ReachNow() Reach {
	switch {
	case s.net.State == NetworkOff:
		return Reach{State: ReachNo, Why: "networking is off"}
	case s.net.State == NetworkOutbound:
		return Reach{State: ReachNo, Why: "outbound only: this machine listens on no address"}
	case s.fault() != "":
		return Reach{State: ReachNo, Why: s.fault()}
	case s.reach == nil:
		return Reach{State: ReachUnknown, Why: "not checked"}
	}
	return s.reach.Get()
}

func (s *Surface) NetCheck(ctx context.Context) (NetCheck, error) {
	nc := NetCheck{State: s.net.State, Listen: s.net.Listen, Fault: s.fault(), Advertised: s.Addrs(),
		Members: []MemberCheck{}, IPv4Only: s.net.State == NetworkOn && s.net.IPv4Only,
		NotAdvertised: s.notAdv()}
	nc.Listening = nc.State == NetworkOn && nc.Fault == ""
	if nc.Advertised == nil {
		nc.Advertised = []string{}
	}
	if nc.State == NetworkOff {
		nc.Reach = s.ReachNow()
		nc.Advice = Advice(nc)
		return nc, nil
	}
	st, err := s.Status(ctx)
	if err != nil {
		return NetCheck{}, err
	}

	shown, err := s.roomLabels(ctx)
	if err != nil {
		return NetCheck{}, err
	}
	for _, r := range st.Rooms {
		if r.ID == s.local {
			continue
		}
		for _, m := range r.Members {
			if m.Node != s.m.ID {
				mc := MemberCheck{Room: r.ID, RoomLabel: cmp.Or(shown[r.ID], r.Label), Node: m.Node, Name: m.Name, Addrs: []wire.AddrCheck{}}
				nc.Members = append(nc.Members, mc)
			}
		}
	}

	type key struct{ node, addr string }
	results := map[key]wire.AddrCheck{}
	var todo []key
	for _, m := range nc.Members {
		if s.book == nil {
			break
		}
		for _, a := range s.book.Addrs(m.Node) {
			k := key{m.Node, a}
			if _, ok := results[k]; ok {
				continue
			}
			if _, why := s.book.Rule(m.Node, a); why != "" {

				results[k] = wire.AddrCheck{Addr: a, Result: wire.ProbeNotTried, Detail: NotDialledDetail(why)}
				continue
			}
			results[k] = wire.AddrCheck{Addr: a, Result: wire.ProbeNotTried, Detail: "over the limit of one check"}
			if len(todo) < maxProbes && s.probe != nil {
				todo = append(todo, k)
			}
		}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, probeParallel)
	for _, k := range todo {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			got := s.probeMember(ctx, k.node, k.addr)
			mu.Lock()
			results[k] = got
			mu.Unlock()
		}()
	}
	wg.Wait()
	var reached []string
	byFamily := map[string][]string{}
	for i := range nc.Members {
		m := &nc.Members[i]
		if s.book != nil {
			for _, a := range s.book.Addrs(m.Node) {
				if r, ok := results[key{m.Node, a}]; ok {
					m.Addrs = append(m.Addrs, r)
					m.Reached = m.Reached || r.Result == wire.ProbeReached
					if r.Result == wire.ProbeReached {
						s.book.Worked(m.Node, a)
					}
					if f := addrbook.Family(a); r.Result == wire.ProbeReached && f != "" && !slices.Contains(byFamily[f], m.Node) {
						byFamily[f] = append(byFamily[f], m.Node)
					}
				}
			}
		}
		if m.Reached && !slices.Contains(reached, m.Node) {
			reached = append(reached, m.Node)
			if s.onReached != nil {
				s.onReached(m.Node)
			}
		}
	}
	if nc.Listening && s.reach != nil && len(reached) > 0 {
		nc.Reach = s.reach.CheckFamilies(ctx, byFamily, true)
	} else {
		nc.Reach = s.ReachNow()
	}
	for i := range nc.Members {
		for _, ci := range nc.Reach.ConnectedIn {
			if ci.Node == nc.Members[i].Node {
				c := ci
				nc.Members[i].ConnectsIn = &c
			}
		}
		if m := &nc.Members[i]; !m.Reached && m.ConnectsIn == nil {
			var tried []string
			for _, a := range m.Addrs {
				if a.Result != wire.ProbeNotTried {
					tried = append(tried, a.Addr)
				}
			}
			if len(tried) > 0 {
				_, since := s.book.Silent(m.Node)
				m.NoAnswer = s.noAnswerAt(m.Node, m.Name, st.Rooms, tried, since)
			}
		}
	}
	nc.Forward = forwardLine(nc)
	nc.Advice = Advice(nc)
	return nc, nil
}

func NotDialledDetail(why string) string {
	return "not dialled: " + why + ", on another machine's word (only an invite's address is dialled as given)"
}

func (s *Surface) probeMember(ctx context.Context, node, addr string) wire.AddrCheck {
	given, why := s.book.Rule(node, addr)
	if why != "" {
		return wire.AddrCheck{Addr: addr, Result: wire.ProbeNotTried, Detail: NotDialledDetail(why)}
	}
	targets, err := addrbook.DialTargets(ctx, addr, given, s.resolve)
	switch {
	case errors.Is(err, wire.ErrAddrRefused):
		return wire.AddrCheck{Addr: addr, Result: wire.ProbeNotTried, Detail: addrbook.RefusedNameDetail}
	case err != nil:
		return wire.AddrCheck{Addr: addr, Result: wire.ProbeUnreachable, Detail: "the name could not be looked up: " + err.Error()}
	}
	var got wire.AddrCheck
	for _, t := range targets {
		got = s.probe.Probe(ctx, node, t)
		if t != addr {
			got.Detail = strings.TrimSpace("at " + t + ": " + got.Detail)
			got.Detail = strings.TrimSuffix(got.Detail, ":")
		}
		if got.Result == wire.ProbeReached || ctx.Err() != nil {
			break
		}
	}
	got.Addr = addr
	return got
}

func forwardLine(nc NetCheck) string {
	_, port, err := net.SplitHostPort(nc.Listen)
	if err != nil || nc.Reach.State == ReachYes || !nc.Listening {
		return ""
	}
	for _, x := range nc.Reach.Saw {
		ip, err := netip.ParseAddr(x)
		if err != nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || ula.Contains(ip) || cgnat.Contains(ip) {
			continue
		}
		a := net.JoinHostPort(ip.String(), port)
		if slices.Contains(nc.Advertised, a) {
			continue
		}
		list := append([]string{a}, nc.Advertised...)
		if len(list) > wire.MaxAddrs {
			list = list[:wire.MaxAddrs]
		}
		q := make([]string, len(list))
		for i, l := range list {
			q[i] = strconv.Quote(l)
		}
		return `"advertise": [` + strings.Join(q, ", ") + `]`
	}
	return ""
}

var (
	ula   = netip.MustParsePrefix("fc00::/7")
	cgnat = netip.MustParsePrefix("100.64.0.0/10")
)

func issuerClause(issuer string) string {
	if issuer == "" {
		return ""
	}
	r := []rune(issuer)
	if len(r) > wire.MaxIssuerRunes {
		issuer = string(r[:wire.MaxIssuerRunes]) + "..."
	}
	return " Its certificate claims the issuer \"" + display.EscapeDisplay(issuer) + "\" (a name anyone can write)."
}

func foreignBase(addr, peer, issuer string, pinned bool) string {
	s := "The address " + display.EscapeDisplay(addr) + " presented a certificate that "
	switch {
	case !pinned:
		s += "is not an a2p2 machine's own."
	case peer == "":
		s += "does not match the pinned identity of the machine it was meant to reach."
	default:
		s += "does not match the pinned identity of " + display.EscapeDisplay(peer) + "."
	}
	return s + issuerClause(issuer) + " a2p2 refused the connection. A TLS-inspecting proxy is one possible cause."
}
