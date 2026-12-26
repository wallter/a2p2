package node

import (
	"fmt"
	"net"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/wire"
)

const otherPeersMayWork = " Other addresses of this peer may still work: a2p2 net check tries each."

func MismatchText(m addrbook.Mismatch, peer string) string {
	if m.Kind == addrbook.MismatchOtherMachine {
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
	case len(reached) == 0 && firstAddr(nc, wire.ProbeIntercepted, false) != nil:
		a := firstAddr(nc, wire.ProbeIntercepted, false)
		return "No member could be reached. " + InterceptedAdvice(a.Addr, a.Issuer, true, true)
	case len(reached) == 0 && firstAddr(nc, wire.ProbeUnreachable, true) != nil:
		return "No member could be reached. " + OnLinkAdviceFor(runtime.GOOS)
	case len(reached) == 0:
		return "No member could be reached from here: check that at least one member is running with networking on, that its " +
			"address is still the one above, and that this network lets connections out (a firewall, proxy or VPN may block them)."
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

func firstAddr(nc NetCheck, result string, onLink bool) *wire.AddrCheck {
	for _, m := range nc.Members {
		for i := range m.Addrs {
			if a := &m.Addrs[i]; a.Result == result && (!onLink || a.OnLink) {
				return a
			}
		}
	}
	return nil
}
