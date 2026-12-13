package node

// Status, peers and alerts: what this machine holds, who else is in its rooms, and what wants a person.

import (
	"context"
	"sort"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// ---- status, peers and alerts ----

// RecentlyAdmittedFor is how long after a machine joined one of this
// machine's rooms status may say it joined and has not been heard from
// yet, instead of saying it is not answering: a machine just admitted
// has not had time to pull its rooms yet (D109). After it, status says
// what it always has.
const RecentlyAdmittedFor = 10 * time.Minute

// PeerView is another machine this one shares a room with.
type PeerView struct {
	Node  string
	Name  string
	Addrs []string
	// Held is the addresses among Addrs that are kept but not dialled,
	// each with why (AddrBook.Held).
	Held []HeldAddr
	// LastHeard is when it last showed what it holds (the observed
	// table); zero if never in this run of its history.
	LastHeard time.Time
	// Joined is when it was admitted into one of the rooms it shares
	// with this machine, for a machine this machine has not heard from
	// yet (LastHeard zero): the room log's newest entry that admits it —
	// the create of a room, whose author is its first member, or an add
	// or admin targeting it — by the entry's Created. Zero when heard
	// from or when the logs held admit nothing. Status says when it
	// joined instead of saying it is not answering (D109).
	Joined time.Time
	// Links are its link URLs a person gave (link_peers, an accepted
	// invite); Offered those it or another member listed, held and never
	// dialled until a person adds one to link_peers (D81).
	Links   []string
	Offered []string
	// Transport is its transport and reachability; nil when this run
	// keeps none.
	Transport *PeerTransport
	// WaitsConfirm is true when this machine's person has a join from it
	// waiting (a2p2 confirm): it wants to be admitted or to rejoin.
	WaitsConfirm bool
}

// StatusView is the machine at a glance: what whoami and peers show.
type StatusView struct {
	Node  string
	Name  string
	Human string // the person's agent id, as entries show it
	// Shared holds every machine key whose short id another machine
	// known here shares: those are written in full.
	Shared map[string]bool
	Local  string
	Rooms  []RoomInfo
	Agents []store.Agent
	Peers  []PeerView
	// Waiting is the number of requests waiting for this machine's person.
	Waiting int
	// Network is what this run applies; Decided the latest decision, which
	// differs while it is being applied; Fault why networking on does not
	// listen.
	Network Network
	Decided Network
	Fault   string
	// ProxyAuth: this run's proxy has credentials (never shown).
	ProxyAuth bool
	// Writers is, per room id, the agents of current members seen writing
	// messages there, newest first: whom an agent can address.
	Writers map[string][]WriterView
	// Levels are the local agents' reading levels that are not the
	// default: an agent and room not listed is at "all".
	Levels []store.AgentLevel
	// Reach is whether members can reach this machine (ReachNow).
	Reach Reach
	// Files is what files take on this machine; RoomFiles each room's
	// setting and use, by room id.
	Files     FilesUsage
	RoomFiles map[string]RoomFilesView
	// Quarantined are the rooms set aside because their stored log does
	// not load in this version (Rooms.Quarantined).
	Quarantined []Quarantine
	// RecordForks is, per room id, how many positions of record streams
	// hold fork evidence (store.Reader.ForkPositions); absent when none.
	RecordForks map[string]int
	// Allowances are the setup permissions open now, and those that ended
	// and were not dismissed since (D98).
	Allowances []AllowanceView
}

// WriterView is an agent seen writing in a room.
type WriterView struct {
	Agent string // agent id, label@short node
	Node  string
	Last  time.Time
}

// maxWriters bounds the writers listed per room.
const maxWriters = 64

func (s *Surface) writers(ctx context.Context, rooms []RoomInfo, x idForms) (map[string][]WriterView, error) {
	out := map[string][]WriterView{}
	err := s.m.st.View(ctx, func(rd *store.Reader) error {
		for _, r := range rooms {
			nodes := make([]string, 0, len(r.Members))
			for _, m := range r.Members {
				nodes = append(nodes, m.Node)
			}
			ws, err := rd.Writers(r.ID, nodes, maxWriters)
			if err != nil {
				return err
			}
			for _, w := range ws {
				out[r.ID] = append(out[r.ID], WriterView{Agent: x.agent(w.Agent, w.Node), Node: w.Node, Last: w.Last})
			}
		}
		return nil
	})
	return out, err
}

// Status gathers rooms, agents and peers.
func (s *Surface) Status(ctx context.Context) (StatusView, error) {
	rooms, err := s.r.List(ctx)
	if err != nil {
		return StatusView{}, err
	}
	s.named(ctx, rooms)
	sort.SliceStable(rooms, func(i, j int) bool { return rooms[i].ID == s.local && rooms[j].ID != s.local })
	ids, err := s.ids(ctx, nil)
	if err != nil {
		return StatusView{}, err
	}
	agents, err := s.Agents(ctx)
	if err != nil {
		return StatusView{}, err
	}
	peers, err := s.peers(ctx, rooms)
	if err != nil {
		return StatusView{}, err
	}
	writers, err := s.writers(ctx, rooms, ids)
	if err != nil {
		return StatusView{}, err
	}
	waiting := 0
	for _, r := range rooms {
		waiting += len(r.Requests)
	}
	decided, err := LoadNetwork(ctx, s.m.st)
	if err != nil {
		return StatusView{}, err
	}
	levels, err := s.AgentLevels(ctx)
	if err != nil {
		return StatusView{}, err
	}
	files, roomFiles, err := s.filesStatus(ctx, rooms)
	if err != nil {
		return StatusView{}, err
	}
	forks := map[string]int{}
	if err := s.m.st.View(ctx, func(rd *store.Reader) error {
		for _, r := range rooms {
			n, err := rd.ForkPositions(r.ID)
			if err != nil {
				return err
			}
			if n > 0 {
				forks[r.ID] = n
			}
		}
		return nil
	}); err != nil {
		return StatusView{}, err
	}
	allowances, err := s.shownAllowances(ctx)
	if err != nil {
		return StatusView{}, err
	}
	return StatusView{Allowances: allowances, RecordForks: forks, Node: s.m.ID, Name: s.name, Human: ids.agent(HumanLabel, s.m.ID), Shared: ids.shared, Local: s.local, Rooms: rooms, Agents: agents,
		Peers: peers, Waiting: waiting, Network: s.net, Decided: decided, Fault: s.fault(), ProxyAuth: s.proxyAuth, Writers: writers,
		Levels: levels, Reach: s.ReachNow(), Files: files, RoomFiles: roomFiles,
		Quarantined: s.r.Quarantined()}, nil
}

// mayBeRemoved: every other member of r has refused this machine as not a
// member, each for MaybeRemovedAfter.
func (s *Surface) mayBeRemoved(r RoomInfo) bool {
	if s.notMb == nil || r.ID == s.local {
		return false
	}
	refused, now, others := s.notMb(r.ID), s.m.now(), 0
	for _, m := range r.Members {
		if m.Node == s.m.ID {
			continue
		}
		others++
		since, ok := refused[m.Node]
		if !ok || now.Sub(since) < MaybeRemovedAfter {
			return false
		}
	}
	return others > 0
}

// named fills in this machine's own name where a room lists it without
// one (its create entry names nobody), and, likewise, the name an admin
// machine gave itself in the preview of a join made here (display only,
// PROTOCOL 5.3): the creator of a room joined by invite is named nowhere
// else.
func (s *Surface) named(ctx context.Context, rooms []RoomInfo) {
	var admins map[string]string
	for i := range rooms {
		rooms[i].MayBeRemoved = s.mayBeRemoved(rooms[i])
		for k := range rooms[i].Members {
			m := &rooms[i].Members[k]
			switch {
			case m.Name != "":
			case m.Node == s.m.ID:
				m.Name = s.name
			default:
				if admins == nil {
					admins, _ = s.m.st.AdminNames(ctx)
					if admins == nil {
						admins = map[string]string{}
					}
				}
				m.Name = admins[m.Node]
			}
		}
	}
}

func (s *Surface) peers(ctx context.Context, rooms []RoomInfo) ([]PeerView, error) {
	// A machine whose join waits for this machine's person: an admitting
	// or rejoining request of its is pending (RoomInfo.Requests, expired
	// invites already left out). Only a member can be a peer here, so this
	// marks the rejoin of a member and, should one be listed before it is
	// admitted, an admit too.
	waiting := map[string]bool{}
	for _, r := range rooms {
		for _, q := range r.Requests {
			switch q.Action {
			case ActionAdmit, ActionAdmitAdmin, ActionRejoin:
				waiting[q.Node] = true
			}
		}
	}
	byNode := map[string]*PeerView{}
	var order []string
	err := s.m.st.View(ctx, func(rd *store.Reader) error {
		heard, err := rd.LastHeard()
		if err != nil {
			return err
		}
		for _, r := range rooms {
			for _, m := range r.Members {
				if m.Node == s.m.ID {
					continue
				}
				p := byNode[m.Node]
				if p == nil {
					p = &PeerView{Node: m.Node, Name: m.Name, LastHeard: heard[m.Node], WaitsConfirm: waiting[m.Node]}
					if s.book != nil {
						p.Addrs, p.Held = s.book.Addrs(m.Node), s.book.Held(m.Node)
						p.Links, p.Offered = s.book.LinkURLs(m.Node), s.book.OfferedLinks(m.Node)
					}
					if s.transports != nil && s.net.State != NetworkOff {
						t := s.transports.Status(m.Node)
						p.Transport = &t
					}
					byNode[m.Node] = p
					order = append(order, m.Node)
				}
			}
		}
		return nil
	})
	out := make([]PeerView, 0, len(order))
	for _, n := range order {
		out = append(out, *byNode[n])
	}
	// A machine this machine has not heard from: when it joined, so that
	// status can say it joined and has not been heard from yet instead of
	// saying it is not answering (D109).
	for i := range out {
		if out[i].LastHeard.IsZero() {
			out[i].Joined = s.admittedAt(ctx, rooms, out[i].Node)
		}
	}
	return out, err
}

// admittedAt is when node was admitted into one of rooms it is a member
// of, from the room logs: the newest accepted entry that admits it — a
// create, whose author is the room's first member, or an add or admin
// targeting it — by the entry's Created; zero when the logs held admit
// nothing. Only the rooms it is a member of are read (peers are members;
// an admission of a machine no longer a member of a room is no longer
// its joining). Best effort: a log that does not read says nothing
// (status shows what it always has).
func (s *Surface) admittedAt(ctx context.Context, rooms []RoomInfo, node string) time.Time {
	var best time.Time
	for _, r := range rooms {
		member := false
		for _, m := range r.Members {
			if m.Node == node {
				member = true
				break
			}
		}
		if !member {
			continue
		}
		rows, err := s.m.st.Log(ctx, r.ID)
		if err != nil {
			continue
		}
		for _, row := range rows {
			if row.State != store.LogAccepted {
				continue
			}
			e, err := core.EntryFromParts(row.Header, row.Sig)
			if err != nil {
				continue
			}
			f := e.Fields()
			var who string
			switch f.Kind {
			case core.EntryCreate:
				who = e.Author()
			case core.EntryAdd, core.EntryAdmin:
				who = f.Target
				if who == "" && e.Key() != nil {
					who = e.Key().NodeID()
				}
			default:
				continue // a remove admits no one
			}
			if who == node && f.Created.After(best) {
				best = f.Created
			}
		}
	}
	return best
}

// Alerts lists what waits for a person; with wait, it waits up to wait for
// something when nothing waits now.
func (s *Surface) Alerts(ctx context.Context, wait time.Duration) ([]Alert, error) {
	if wait < 0 || wait > MaxWait {
		return nil, userErr("wait is 0 to 120 seconds")
	}
	deadline := time.Now().Add(wait)
	for {
		wakes := s.wakes(ctx, "")
		as, err := s.r.Alerts(ctx)
		if err != nil {
			return nil, err
		}
		if rs, err := s.RoomList(ctx, ""); err == nil {
			for _, r := range rs {
				if r.MayBeRemoved {
					as = append(as, Alert{Kind: AlertRemoved, Room: r.ID, Text: "room " + Isolate(EscapeDisplay(r.Label)) + ": " + MaybeRemovedText})
				}
			}
			as = append(as, s.transportAlerts(rs)...)
		} else {
			return nil, err
		}
		vs, err := s.shownAllowances(ctx)
		if err != nil {
			return nil, err
		}
		as = append(as, allowanceAlerts(vs)...)
		if f := s.fault(); f != "" && s.net.State == NetworkOn {
			as = append(as, Alert{Kind: AlertNetwork, Text: "networking is on, " + f})
		}
		if a, ok, err := s.decisionAlert(ctx); err != nil {
			return nil, err
		} else if ok {
			as = append(as, a)
		}
		qs, err := s.Questions(ctx)
		if err != nil {
			return nil, err
		}
		for _, q := range qs {
			if !Asks(q) {
				continue // a reply to the person is not a question: it waits under "For you"
			}
			who := EscapeDisplay(q.From)
			if m := AuthorMark(q.From, q.Here); m != "" {
				who += " [" + m + "]"
			}
			if q.Edited {
				who += " [edited]"
			}
			if c := ChangedWords(q.ChangedBy, q.Here); c != "" {
				who += " [" + c + "]"
			}
			as = append(as, Alert{Kind: AlertQuestion, ID: q.ID, Room: q.Room, Since: q.Created, Text: who + " asks: " + EscapeDisplayText(q.Text)})
		}
		if len(as) > 0 || wait == 0 {
			return as, err
		}
		if !waitAny(ctx, wakes, deadline) {
			return as, ctx.Err()
		}
	}
}
