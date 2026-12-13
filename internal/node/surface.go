package node

// Surface is the thin layer the local API, the MCP shim, the CLI, the page
// and the hooks call (PROTOCOL sections 6 and 7). It adds only what
// those surfaces need and the new path does not have by itself: rooms named
// by label, the default local room, agent ids (label@short node), the
// unread summary for hooks, waiting reads, history and trace. Behaviour
// stays in Machine, Rooms and Joiner; nothing here knows HTTP or JSON.
// This file holds the Surface, its options and what every part uses; the
// rest of it is in the surface_*.go files, named for what they serve.

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// LocalLabel is the label of the room only this machine is in.
const LocalLabel = "local"

// HumanLabel is the agent label of the person who runs this machine (as in
// v0.2): ask_human sends to it, and the page, the CLI and confirm act as it.
const HumanLabel = "human"

// Everyone, as the only element of to, sends to everyone in the room.
const Everyone = "everyone"

// Bounds of the surfaces.
const (
	DefaultInboxLimit = 50
	MaxInboxLimit     = 200
	DefaultHistory    = 50
	MaxHistory        = 500
	MaxWait           = 120 * time.Second
	firstLineRunes    = 80
	maxFirstLines     = 10
)

// SurfaceOpts configures a Surface.
type SurfaceOpts struct {
	Name   string          // this machine's label
	Joiner *Joiner         // nil: joining is unavailable
	Book   *AddrBook       // where peers' addresses are learned; nil: none
	Addrs  func() []string // where joiners and peers reach this machine; empty: no listener
	// Links are this machine's own link URLs (config.json link_advertise,
	// only while networking is on): they go into the invites it makes
	// (core.TokenMaxLinks at most). Pulls carry them through ExchangeOpts.
	Links []string
	// Network is the networking state this run applies (zero: off).
	Network Network
	// NetworkFault, if set, says why networking on does not listen (the
	// address could not be bound, or the listener stopped); "" when it does.
	NetworkFault func() string
	// OnNetwork, if set, is called after a networking decision is
	// recorded: the daemon applies it at once.
	OnNetwork func(Network)
	// NotMember, if set, lists the peers that keep refusing this machine
	// as not a member of a room, with since when (Exchange.NotMemberSince).
	NotMember func(room string) map[string]time.Time
	// Probe, if set, tries members' addresses for a2p2 net check; Reach,
	// if set, is the run's dial-back state (only a run that listens).
	Probe Prober
	Reach *Reacher
	// Resolve, if set, looks up the names members give, for net check
	// (nil: the system's resolver); the pull client has its own.
	Resolve Resolver
	// NotAdvertised is the configured addresses left out, each with why.
	NotAdvertised []string
	// SaveProxyCredentials, if set, keeps a networking decision's proxy
	// credentials outside the decision (the daemon's proxy-credentials
	// file, mode 0600), with the id of the decision they belong to, so
	// that a decision never runs with another's; "" removes them. Nil:
	// credentials are refused.
	SaveProxyCredentials func(decision, creds string) error
	// ProxyAuth: this run's proxy has credentials (status says so, never
	// what they are).
	ProxyAuth bool
	// Transports, if set, is each peer's transport and reachability (the
	// daemon's peer.Chooser), for status, net check and network alerts.
	Transports TransportView
}

// MaybeRemovedAfter is how long every other member of a room must have
// refused this machine as not a member before the surfaces say it may
// have been removed.
const MaybeRemovedAfter = 10 * time.Minute

// MaybeRemovedText is what the surfaces say of such a room.
const MaybeRemovedText = "this machine may have been removed from this room; ask an admin"

// Surface serves the surfaces of one machine.
type Surface struct {
	m       *Machine
	act     activeMarks
	r       *Rooms
	j       *Joiner
	book    *AddrBook
	name    string
	addrs   func() []string
	local   string
	net     Network
	fault   func() string
	onNet   func(Network)
	notMb   func(room string) map[string]time.Time
	probe   Prober
	reach   *Reacher
	resolve Resolver
	notAdv  []string
	links   []string // this machine's link URLs, for its invites
	// saveCreds, proxyAuth and transports: SurfaceOpts'.
	saveCreds  func(decision, creds string) error
	proxyAuth  bool
	transports TransportView
	// waiting, if set (tests), is called each time Inbox starts to wait:
	// a readiness barrier.
	waiting func()
	// making holds one invite at a time from finding no room to making it
	// (InviteMaking).
	making sync.Mutex
	// scanned, if set (tests and the benchmark build), is told of each
	// look Inbox takes: how many rooms it walked and when it began.
	scanned func(rooms int, began time.Time)
	// fallback, if set (tests), is called when a waiting Inbox looks again
	// because its wait timed out, not because a wake came; at is when the
	// wait ended, before its waiter was taken off the lists.
	fallback func(label string, at time.Time)
}

// OpenSurface prepares the surfaces over m and r: it creates the local
// room on first start (this machine its only member and admin) and
// registers the human.
func OpenSurface(ctx context.Context, m *Machine, r *Rooms, o SurfaceOpts) (*Surface, error) {
	s := &Surface{m: m, r: r, j: o.Joiner, book: o.Book, name: o.Name, addrs: o.Addrs, local: localRoomID(m.ID),
		net: o.Network, fault: o.NetworkFault, onNet: o.OnNetwork, notMb: o.NotMember,
		probe: o.Probe, reach: o.Reach, resolve: o.Resolve, notAdv: o.NotAdvertised, links: ownLinks(o.Links),
		saveCreds: o.SaveProxyCredentials, proxyAuth: o.ProxyAuth, transports: o.Transports}
	if s.fault == nil {
		s.fault = func() string { return "" }
	}
	if s.net.State == "" {
		s.net.State = NetworkOff
	}
	if s.addrs == nil {
		s.addrs = func() []string { return nil }
	}
	switch _, err := r.Gen(s.local); {
	case errors.Is(err, ErrNoRoom) && r.isQuarantined(s.local):
		// A local room set aside stays as it is (Quarantined).
	case errors.Is(err, ErrNoRoom):
		if err := s.createLocal(ctx); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	}
	if _, err := s.Register(ctx, HumanLabel, HumanLabel, ""); err != nil {
		return nil, err
	}
	if err := s.SeedBook(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// localRoomID is the local room's id: fixed per machine, so it is found
// again without being stored, and of the form of PROTOCOL section 0.
func localRoomID(node string) string {
	h := sha512.Sum384([]byte("a2p2 local room\x00" + node))
	return "r_" + hex.EncodeToString(h[:16])
}

func (s *Surface) createLocal(ctx context.Context) error {
	r := s.r
	e, err := core.NewEntry(r.m.key, core.EntryFields{Room: s.local, Seq: 1, Kind: core.EntryCreate, Label: LocalLabel,
		Created: r.m.now()})
	if err != nil {
		return err
	}
	v, err := e.Verified(nil) // a create entry carries its own key
	if err != nil {
		return err
	}
	return r.pin(ctx, v)
}

// LocalRoom is the id of the local room.
func (s *Surface) LocalRoom() string { return s.local }

// HumanID is the agent id of this machine's person.
func (s *Surface) HumanID() string { return s.agentID(HumanLabel, s.m.ID) }

// Addrs are where other machines reach this one; empty when networking is off.
func (s *Surface) Addrs() []string { return s.addrs() }

func (s *Surface) agentID(label, node string) string { return label + "@" + short(node) }

// AgentID renders an addressee as an agent id.
func AgentID(a core.Addressee) string { return a.Agent + "@" + short(a.Node) }

// label checks that agent is an agent id of this machine and returns its
// label. The machine part is its short id or, as entries and status write
// it when another machine shares the short id, its full key.
func (s *Surface) label(agent string) (string, error) {
	l, node, ok := strings.Cut(agent, "@")
	if !ok || (node != short(s.m.ID) && node != s.m.ID) || !core.ValidLabel(l) {
		return "", userErr("%q is not an agent on this machine", agent)
	}
	return l, nil
}

// ownLinks keeps the valid link URLs of a machine's own advertisement, at
// most core.TokenMaxLinks, without repeats.
func ownLinks(in []string) []string {
	var out []string
	for _, u := range in {
		if core.ValidLinkURL(u) && !slices.Contains(out, u) && len(out) < core.TokenMaxLinks {
			out = append(out, u)
		}
	}
	return out
}
