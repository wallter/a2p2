package node

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"github.com/wallter/a2p2/internal/display"
	"net"
	"net/netip"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	ProbeReached     = "reached"
	ProbeRefused     = "refused"
	ProbeTimeout     = "timed_out"
	ProbeWrongKey    = "wrong_key"
	ProbeNotA2P2     = "not_a2p2"
	ProbeIntercepted = "intercepted"
	ProbeUnreachable = "unreachable"
	ProbeNotTried    = "not_tried"
)

const (
	maxProbes     = 64
	probeParallel = 8
)

type AddrCheck struct {
	Addr   string `json:"addr"`
	Result string `json:"result"`
	MS     int64  `json:"ms"`

	Node   string `json:"node,omitempty"`
	Detail string `json:"detail,omitempty"`

	Issuer string `json:"issuer,omitempty"`

	OnLink bool `json:"on_link,omitempty"`
}

type Prober interface {
	Probe(ctx context.Context, node, addr string) AddrCheck
}

type MemberCheck struct {
	Room      string      `json:"room"`
	RoomLabel string      `json:"room_label"`
	Node      string      `json:"node"`
	Name      string      `json:"name,omitempty"`
	Reached   bool        `json:"reached"`
	Addrs     []AddrCheck `json:"addrs"`

	ConnectsIn *ConnectIn `json:"connects_in,omitempty"`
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
				mc := MemberCheck{Room: r.ID, RoomLabel: cmp.Or(shown[r.ID], r.Label), Node: m.Node, Name: m.Name, Addrs: []AddrCheck{}}
				nc.Members = append(nc.Members, mc)
			}
		}
	}

	type key struct{ node, addr string }
	results := map[key]AddrCheck{}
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

				results[k] = AddrCheck{Addr: a, Result: ProbeNotTried, Detail: NotDialledDetail(why)}
				continue
			}
			results[k] = AddrCheck{Addr: a, Result: ProbeNotTried, Detail: "over the limit of one check"}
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
					m.Reached = m.Reached || r.Result == ProbeReached
					if r.Result == ProbeReached {
						s.book.Worked(m.Node, a)
					}
					if f := AddrFamily(a); r.Result == ProbeReached && f != "" && !slices.Contains(byFamily[f], m.Node) {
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
	}
	nc.Forward = forwardLine(nc)
	nc.Advice = Advice(nc)
	return nc, nil
}

func NotDialledDetail(why string) string {
	return "not dialled: " + why + ", on another machine's word (only an invite's address is dialled as given)"
}

func (s *Surface) probeMember(ctx context.Context, node, addr string) AddrCheck {
	given, why := s.book.Rule(node, addr)
	if why != "" {
		return AddrCheck{Addr: addr, Result: ProbeNotTried, Detail: NotDialledDetail(why)}
	}
	targets, err := DialTargets(ctx, addr, given, s.resolve)
	switch {
	case errors.Is(err, ErrAddrRefused):
		return AddrCheck{Addr: addr, Result: ProbeNotTried, Detail: RefusedNameDetail}
	case err != nil:
		return AddrCheck{Addr: addr, Result: ProbeUnreachable, Detail: "the name could not be looked up: " + err.Error()}
	}
	var got AddrCheck
	for _, t := range targets {
		got = s.probe.Probe(ctx, node, t)
		if t != addr {
			got.Detail = strings.TrimSpace("at " + t + ": " + got.Detail)
			got.Detail = strings.TrimSuffix(got.Detail, ":")
		}
		if got.Result == ProbeReached || ctx.Err() != nil {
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
		if len(list) > MaxAddrs {
			list = list[:MaxAddrs]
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

func InterceptedDetail(issuer string) string {
	if issuer == "" {
		return "the certificate there is not the other machine's own"
	}
	return "the certificate there claims the issuer \"" + issuer + "\"; it is not the other machine's own"
}

const MaxIssuerRunes = 64

func issuerClause(issuer string) string {
	if issuer == "" {
		return ""
	}
	r := []rune(issuer)
	if len(r) > MaxIssuerRunes {
		issuer = string(r[:MaxIssuerRunes]) + "..."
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

const otherPeersMayWork = " Other addresses of this peer may still work: a2p2 net check tries each."

func MismatchText(m AddrMismatch, peer string) string {
	if m.Kind == MismatchOtherMachine {
		return "The address " + display.EscapeDisplay(m.Addr) + " answered as a different a2p2 machine than " +
			display.EscapeDisplay(peer) + ". It may now belong to someone else, and a2p2 refused it." + otherPeersMayWork
	}
	return foreignBase(m.Addr, peer, m.Issuer, true) + otherPeersMayWork
}

func InterceptedAdvice(addr, issuer string, pinned, short bool) string {
	s := foreignBase(addr, "", issuer, pinned)
	if short {
		return s
	}
	return s + " Options: use a2p2 between machines inside this network; ask the network's administrators whether " +
		"this destination can be exempt from inspection; or connect from another network."
}

const OnLinkAdvice = "The address is on a network this machine is attached to, yet cannot be reached: a VPN or " +
	"firewall on this machine is probably blocking local-network access. Reach the other machine another way, " +
	"for example its public address with a forwarded port, or a member both machines can reach."

func OnLinkAdviceFor(goos string) string {
	if goos == "darwin" {
		return "The address is on a network this machine is attached to, yet cannot be reached. macOS ties local-network " +
			"access to the app that started a2p2, which may be an editor whose agent ran a command, and it was seen to " +
			"end when that app quit: run a2p2 stop, then " +
			"a2p2 status in a terminal that stays open. If that does not help, allow that app in System Settings > " +
			"Privacy & Security > Local Network, and check for a VPN or firewall on this machine."
	}
	return OnLinkAdvice
}

func Advice(nc NetCheck) string {
	nodes, reached, in := map[string]bool{}, map[string]bool{}, map[string]bool{}
	known := false
	for _, m := range nc.Members {
		nodes[m.Node] = true
		if m.Reached {
			reached[m.Node] = true
		}
		if m.ConnectsIn != nil {
			in[m.Node] = true
		}
		known = known || len(m.Addrs) > 0
	}

	var cut []string
	roomReached, label := map[string]bool{}, map[string]string{}
	for _, m := range nc.Members {
		roomReached[m.Room] = roomReached[m.Room] || m.Reached
		label[m.Room] = m.RoomLabel
	}
	for room, ok := range roomReached {
		if !ok {
			cut = append(cut, label[room])
		}
	}
	slices.Sort(cut)
	cut = slices.Compact(cut)
	port := ""
	if _, p, err := net.SplitHostPort(nc.Listen); err == nil {
		port = p
	}
	switch {
	case nc.State == NetworkOff:
		return "Networking is off, so nothing was tried; to take part, run a2p2 net on (or a2p2 net on --outbound-only " +
			"if this machine cannot accept connections)."
	case nc.State == NetworkOn && nc.Fault != "":
		return "This machine could not listen (" + nc.Fault + "); choose another address with a2p2 net on ADDR, " +
			"or run it as outbound-only with a2p2 net on --outbound-only."
	case len(nodes) == 0:
		return "No other machine is in this machine's rooms yet; to test an address before an invite, " +
			"run a2p2 net check HOST:PORT."
	case len(reached) == 0 && !known && nc.Listening && len(in) > 0:
		verb := "connect"
		if len(in) == 1 {
			verb = "connects"
		}
		s := fmt.Sprintf("%d of %d members %s in to this machine", len(in), len(nodes), verb)
		if len(in) == len(nodes) {
			return s + "; nothing to do."
		}
		return s + "; the others have said nowhere they listen and have not connected in within the last " +
			fmt.Sprintf("%d minutes (they may be asleep or offline).", int(InboundFor/time.Minute))
	case len(reached) == 0 && !known && nc.Listening:
		return fmt.Sprintf("No member has said where it listens, and none has connected in within the last %d "+
			"minutes: each may connect out only and be asleep or offline; nothing to fix on this machine.",
			int(InboundFor/time.Minute))
	case len(reached) == 0 && firstAddr(nc, ProbeIntercepted, false) != nil:
		a := firstAddr(nc, ProbeIntercepted, false)
		return "No member could be reached. " + InterceptedAdvice(a.Addr, a.Issuer, true, true)
	case len(reached) == 0 && firstAddr(nc, ProbeUnreachable, true) != nil:
		return "No member could be reached. " + OnLinkAdviceFor(runtime.GOOS)
	case len(reached) == 0:
		return "No member could be reached from here: check that this network lets connections out (a firewall, " +
			"proxy or VPN may block them) and that at least one member is running with networking on."
	case nc.State == NetworkOutbound:
		s := fmt.Sprintf("This machine connects out only, which works while one member of each room accepts "+
			"connections; %d of %d members were reached", len(reached), len(nodes))
		if len(cut) > 0 {
			s += ", none in " + strings.Join(cut, ", ")
		}
		return s + "."
	case nc.Reach.State == ReachNo && nc.Forward != "":
		return "Members cannot connect to this machine; if you forwarded port " + port + " on the router to it by " +
			"hand, add " + nc.Forward + " to config.json and restart, otherwise run it as outbound-only " +
			"(a2p2 net on --outbound-only)."
	case nc.Reach.State == ReachNo:
		s := "Members cannot connect to this machine: run it as outbound-only (a2p2 net on --outbound-only) and make " +
			"sure at least one member of each room is reachable"
		if port != "" {
			s += ", or let connections in to port " + port + " (firewall, router)"
		}
		return s + "."
	case nc.Reach.State == ReachUnknown:
		return "Members were reached, but none could test connecting back (" + nc.Reach.Why + "); ask a member's " +
			"person to run a2p2 net check there."
	case len(reached) < len(nodes):
		return fmt.Sprintf("This machine reaches %d of %d members and they can reach it; the others may be "+
			"asleep, offline or reachable only by connecting out themselves.", len(reached), len(nodes))
	}
	return "This machine reaches every member and they can reach it; nothing to do."
}

func firstAddr(nc NetCheck, result string, onLink bool) *AddrCheck {
	for _, m := range nc.Members {
		for i := range m.Addrs {
			if a := &m.Addrs[i]; a.Result == result && (!onLink || a.OnLink) {
				return a
			}
		}
	}
	return nil
}
