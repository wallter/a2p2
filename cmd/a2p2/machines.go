// What status and doctor say of the other machines and of this machine's
// listener: one rule for both.
package main

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

type presence int

const (
	heard   presence = iota // within node.QuietAfter
	unknown                 // too early to tell, or not expected
	silent                  // for longer: it does not answer
)

// presenceOf says when a machine was last heard from. One never heard from is
// silent once the daemon has run for node.QuietAfter.
func presenceOf(p localapi.Peer, st localapi.Status) (presence, string) {
	since := cmp.Or(p.LastHeard, st.ListenersSince)
	at, err := time.Parse(time.RFC3339, since)
	quiet := err == nil && time.Since(at) > node.QuietAfter
	switch {
	case p.WaitsConfirm:
		return unknown, "waits for your a2p2 confirm"
	case p.LastHeard == "" && p.Joined != "":
		return unknown, "joined " + clock(p.Joined) + ", not heard from yet"
	case cmp.Or(st.Network.Applied, st.Network.State) == node.NetworkOff:
		return unknown, "not asked: networking is off here"
	case quiet && p.NoAnswer != nil: // its text says what to do
		return silent, "not heard from since " + clock(since)
	case quiet:
		return silent, "not heard from since " + clock(since) + "; a2p2 net check tries it now"
	case p.LastHeard == "":
		return unknown, "not heard from in this run"
	}
	return heard, "last heard " + clock(p.LastHeard)
}

func machineCheck(p localapi.Peer, st localapi.Status) harness.Check {
	who := machineShown(p.Node, p.IDShared)
	state, info := presenceOf(p, st)
	if h := heldText(p.Held); h != "" {
		info += "; " + h
	}
	ch := harness.Check{Name: "machine " + display.EscapeDisplay(p.Name) + " (" + who + ")", OK: true, Info: info}
	switch {
	case p.OtherVersion:
		ch.Info = "warning: " + node.OtherVersionText(cmp.Or(p.Name, who))
	case p.NoAnswer != nil:
		ch.Info = "warning: " + info + ". " + p.NoAnswer.Text
	case state == silent:
		ch.Info = "warning: " + info
	case state == unknown:
		ch.Status = harness.StatusNotChecked
	}
	return ch
}

// notListening is why networking is on and this machine accepts no connection.
func notListening(n localapi.Network) string {
	if n.State == node.NetworkOn && n.Applied == node.NetworkOutbound && n.Reason != localapi.BeingApplied {
		return n.Reason
	}
	return ""
}

func networkCheck(st localapi.Status) harness.Check {
	ch := harness.Check{Name: "network", OK: true}
	switch state := cmp.Or(st.Network.Applied, st.Network.State); {
	case notListening(st.Network) != "":
		ch.OK, ch.Info = false, "on, but "+display.EscapeDisplay(notListening(st.Network))
		ch.Fix = networkFix(notListening(st.Network))
	case len(st.Listen) > 0:
		ch.Info = "reachable at " + escapeAll(st.Listen, ", ")
	case state == node.NetworkOutbound:
		ch.Info = "outbound only: connects to members, accepts no incoming connections; invite and approve joins from an admin that listens"
	case state == node.NetworkOn:
		ch.Info = "on, and no address to give to others"
	default:
		ch.Info = "off: this machine only (a2p2 net on to enable)"
	}
	return ch
}

// networkFix is what to do when this machine cannot listen, by what the system
// said of the address.
func networkFix(reason string) string {
	has := func(words ...string) bool {
		return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(reason, w) })
	}
	switch {
	case has("address already in use", "Only one usage of each socket address"):
		return "stop the program that has the port, and a2p2 tries again within a minute. Or choose another address with a2p2 net on ADDR, or run a2p2 net off"
	case has("cannot assign requested address", "can't assign requested address", "requested address is not valid in its context"):
		return "the address is not one of this computer now. Choose one that is with a2p2 net on ADDR, or listen on all of them with a2p2 net on. If it comes back, a2p2 listens within a minute"
	}
	return "choose another address with a2p2 net on ADDR, or run a2p2 net off. a2p2 tries the same one again within a minute"
}
