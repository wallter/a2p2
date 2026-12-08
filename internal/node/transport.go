package node

import (
	"context"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// The transports a peer can be on (DESIGN "Choosing pinned or link").
const (
	TransportPinned   = "pinned"
	TransportLink     = "link"            // link only, a person's decision
	TransportFallback = "link (fallback)" // pinned addresses failing
)

// UnreachableAfter is how long a peer this machine can dial may go without
// a verified success before a network alert says so, in every mode.
const UnreachableAfter = 10 * time.Minute

// DecisionAlertFor is how long a networking decision that adds, changes or
// drops a proxy or the link is shown as a network alert (D80, D81).
const DecisionAlertFor = 24 * time.Hour

// PeerTransport is a peer's transport and, separately, its reachability.
type PeerTransport struct {
	// Transport is pinned, link or link (fallback).
	Transport string `json:"transport"`
	// FallbackSince is when the pinned addresses began to fail, in
	// fallback (the alert's time).
	FallbackSince time.Time `json:"fallback_since,omitzero"`
	// Verified is the last verified success, over VerifiedVia: a signed
	// answer or a pinned session proof.
	Verified    time.Time `json:"verified,omitzero"`
	VerifiedVia string    `json:"verified_via,omitempty"`
	// Failure is why the last attempt failed, at FailedAt; empty after a
	// success.
	Failure  string    `json:"failure,omitempty"`
	FailedAt time.Time `json:"failed_at,omitzero"`
	// UnreachableSince, when the peer has an address or link URL this
	// machine would dial, is when the time without a verified success
	// began: the last success, or when this run began to watch the peer.
	// Zero when there is nothing to dial.
	UnreachableSince time.Time `json:"unreachable_since,omitzero"`
}

// TransportView gives each peer's transport and reachability (the
// daemon's peer.Chooser).
type TransportView interface {
	Status(peer string) PeerTransport
}

// PeerReach is a peer, its name as the rooms record it, and its
// transport.
type PeerReach struct {
	Node string
	Name string
	PeerTransport
}

// alertTime is how network alerts write a time.
func alertTime(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }

// peerWho names a peer in an alert: its name (escaped, from another
// machine) and short id.
func peerWho(node, name string) string {
	if name == "" {
		return core.ShortNode(node)
	}
	return Isolate(EscapeDisplay(name)) + " (" + core.ShortNode(node) + ")"
}

// TransportAlerts are the network alerts of peers at now: one for the
// whole of an automatic fallback to the link, and one for a peer with
// something to dial and no verified success for UnreachableAfter.
func TransportAlerts(now time.Time, peers []PeerReach) []Alert {
	var out []Alert
	for _, p := range peers {
		who := peerWho(p.Node, p.Name)
		if p.Transport == TransportFallback {
			out = append(out, Alert{Kind: AlertNetwork, Node: p.Node, Since: p.FallbackSince,
				Text: who + ": pinned connections fail since " + alertTime(p.FallbackSince) +
					"; using its HTTPS address, which the network operator can read"})
		}
		if u := p.UnreachableSince; !u.IsZero() && now.Sub(u) >= UnreachableAfter {
			why := "no verified answer"
			if p.Failure != "" {
				why = EscapeDisplay(p.Failure)
			}
			out = append(out, Alert{Kind: AlertNetwork, Node: p.Node, Since: u,
				Text: who + " unreachable over " + p.Transport + " since " + alertTime(u) + ": " + why})
		}
	}
	return out
}

// DecisionChange says what decision n changes about the proxy and the
// link against the one before it, prev; "" when nothing.
func DecisionChange(prev, n Network) string {
	var parts []string
	switch {
	case prev.Proxy == "" && n.Proxy != "":
		parts = append(parts, "peer dials go through the HTTP proxy "+n.Proxy)
	case prev.Proxy != "" && n.Proxy == "":
		parts = append(parts, "the HTTP proxy "+prev.Proxy+" is no longer used")
	case prev.Proxy != n.Proxy:
		parts = append(parts, "the HTTP proxy is now "+n.Proxy+" (was "+prev.Proxy+")")
	}
	if n.Proxy != "" && prev.Proxy != "" && prev.NoProxy != n.NoProxy {
		parts = append(parts, "dialled without the proxy (NO_PROXY): "+orNone(n.NoProxy))
	} else if n.Proxy != "" && prev.Proxy == "" && n.NoProxy != "" {
		parts = append(parts, "except "+n.NoProxy)
	}
	switch {
	case n.LinkOnly && !prev.LinkOnly:
		parts = append(parts, "members with an HTTPS address a person gave are reached only there, which the network operator can read")
	case n.Link && !prev.Link:
		parts = append(parts, "members' HTTPS addresses a person gave are used when direct ones fail, which the network operator can read")
	case !n.Link && prev.Link:
		parts = append(parts, "members' HTTPS addresses are no longer used")
	case n.Link && prev.LinkOnly && !n.LinkOnly:
		parts = append(parts, "direct addresses are tried first again, HTTPS addresses only when they fail")
	}
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += "; "
		}
		out += p
	}
	return out
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// decisionAlertScan bounds how many recent decisions decisionAlert reads.
const decisionAlertScan = 64

// decisionAlert is the network alert of the latest networking decision
// that changed the proxy or the link against the one before it, for
// DecisionAlertFor after it: a later decision that repeats the same
// settings does not end it early.
func (s *Surface) decisionAlert(ctx context.Context) (Alert, bool, error) {
	qs, err := s.m.st.RecentDecisions(ctx, store.RequestNetwork, decisionAlertScan+1)
	if err != nil {
		return Alert{}, false, err
	}
	now := s.m.now()
	for i := range qs {
		n := networkOf(qs[i])
		if now.Sub(n.At) >= DecisionAlertFor {
			break // older ones are past their window too
		}
		var prev Network
		if i+1 < len(qs) {
			prev = networkOf(qs[i+1])
		}
		if what := DecisionChange(prev, n); what != "" {
			return Alert{Kind: AlertNetwork, ID: n.Request, Since: n.At,
				Text: "networking decision " + n.Request + " at " + alertTime(n.At) + ": " + what}, true, nil
		}
	}
	return Alert{}, false, nil
}

// transportAlerts are TransportAlerts for the members of rooms, while
// networking is not off.
func (s *Surface) transportAlerts(rooms []RoomInfo) []Alert {
	if s.transports == nil || s.net.State == NetworkOff {
		return nil
	}
	return TransportAlerts(s.m.now(), s.peerReach(rooms))
}

// peerReach is each other member of rooms, once, with its transport.
func (s *Surface) peerReach(rooms []RoomInfo) []PeerReach {
	var out []PeerReach
	seen := map[string]bool{}
	for _, r := range rooms {
		for _, m := range r.Members {
			if m.Node == s.m.ID || seen[m.Node] {
				continue
			}
			seen[m.Node] = true
			out = append(out, PeerReach{Node: m.Node, Name: m.Name, PeerTransport: s.transports.Status(m.Node)})
		}
	}
	return out
}
