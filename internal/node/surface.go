package node

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/grants"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

const LocalLabel = "local"

const HumanLabel = store.PersonLabel

const Everyone = "everyone"

const (
	DefaultInboxLimit = 50
	MaxInboxLimit     = 200
	DefaultHistory    = 50
	MaxHistory        = 500
	MaxWait           = 120 * time.Second
	firstLineRunes    = 80
	maxFirstLines     = 10
)

type SurfaceOpts struct {
	Name   string
	Joiner *Joiner
	Book   *addrbook.Book
	Addrs  func() []string

	Network Network

	NetworkFault func() string

	OnNetwork func(Network)

	OnReached func(node string)

	NotMember func(room string) map[string]time.Time

	Probe wire.Prober
	Reach *Reacher

	Resolve addrbook.Resolver

	NotAdvertised func() []string

	AgentStatus *AgentBoard

	// Live asks the harnesses for their open sessions. Its answer is shared: do
	// not change it.
	Live func(context.Context) (LiveSessions, error)
	// Alive says whether a process of this computer still runs.
	Alive func(pid int) bool

	// OnGrants hears that a computer or device got or lost its permission. It
	// must not block.
	OnGrants func()
}

const MaybeRemovedAfter = 10 * time.Minute

const MaybeRemovedText = "this machine may have been removed from this room; ask an admin"

type Surface struct {
	m         *Machine
	opened    time.Time
	act       activeMarks
	sessions  sessionMemory
	r         *Rooms
	j         *Joiner
	book      *addrbook.Book
	name      string
	addrs     func() []string
	local     string
	net       Network
	fault     func() string
	onNet     func(Network)
	onReached func(node string)
	notMb     func(room string) map[string]time.Time
	probe     wire.Prober
	reach     *Reacher
	resolve   addrbook.Resolver
	notAdv    func() []string

	board *AgentBoard
	live  func(context.Context) (LiveSessions, error)

	page   pageParts
	lists  listHolds
	grants *grants.Book

	waiting func()

	making sync.Mutex

	scanned func(rooms int, began time.Time)

	fallback func(label string, at time.Time)

	beforeAddressees func()
}

func OpenSurface(ctx context.Context, m *Machine, r *Rooms, o SurfaceOpts) (*Surface, error) {
	s := &Surface{m: m, opened: m.now(), r: r, j: o.Joiner, book: o.Book, name: o.Name, addrs: o.Addrs, local: localRoomID(m.ID),
		net: o.Network, fault: o.NetworkFault, onNet: o.OnNetwork, onReached: o.OnReached, notMb: o.NotMember,
		probe: o.Probe, reach: o.Reach, resolve: o.Resolve, notAdv: o.NotAdvertised,
		board: o.AgentStatus, live: o.Live, sessions: sessionMemory{alive: o.Alive}}
	s.grants = grants.New(grants.Opts{Store: m.st, Self: m.ID, Now: m.now, Rand: m.rand, Shares: r.sharesGrantRoom, NameOf: r.nameOf,
		Rooms: s.roomLabels, Changed: o.OnGrants})
	if s.board == nil {
		s.board = NewAgentBoard()
	}
	if s.fault == nil {
		s.fault = func() string { return "" }
	}
	if s.net.State == "" {
		s.net.State = NetworkOff
	}
	if s.addrs == nil {
		s.addrs = func() []string { return nil }
	}
	if s.notAdv == nil {
		s.notAdv = func() []string { return nil }
	}
	switch _, err := r.Gen(s.local); {
	case errors.Is(err, ErrNoRoom) && r.isQuarantined(s.local):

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
	v, err := e.Verified(nil)
	if err != nil {
		return err
	}
	return r.pin(ctx, v)
}

func (s *Surface) MachineID() string { return s.m.ID }

func (s *Surface) Name() string { return s.name }

func (s *Surface) LocalRoom() string { return s.local }

func (s *Surface) HumanID() string { return s.agentID(HumanLabel, s.m.ID) }

func (s *Surface) Addrs() []string { return s.addrs() }

func (s *Surface) agentID(label, node string) string { return label + "@" + short(node) }

func AgentID(a core.Addressee) string { return a.Agent + "@" + short(a.Node) }

func (s *Surface) label(agent string) (string, error) {
	l, node, ok := strings.Cut(agent, "@")
	if !ok || (node != short(s.m.ID) && node != s.m.ID) || !core.ValidLabel(l) {
		return "", userErr("%q is not an agent on this machine", agent)
	}
	return l, nil
}
