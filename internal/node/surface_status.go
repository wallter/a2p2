package node

// Status, peers and alerts: what this machine holds, who else is in its rooms, and what wants a person.

import (
	"context"
	"sort"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// ---- status, peers and alerts ----

// RecentlyAdmittedFor is how long after this machine's person confirmed
// a machine's join status may say it joined and has not been heard from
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
	// Joined is when this machine's person confirmed its join (or
	// rejoin) of one of this machine's rooms, by this machine's clock,
	// within RecentlyAdmittedFor, for a machine this machine has not heard
	// from yet (LastHeard zero); zero otherwise. Status says it joined
	// instead of saying it is not answering (D109).
	Joined time.Time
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
	Shared        map[string]bool
	Local         string
	Rooms         []RoomInfo
	Agents        []store.Agent
	AgentsOmitted int
	Peers         []PeerView
	// Waiting is the number of requests waiting for this machine's person.
	Waiting int
	// Network is what this run applies; Decided the latest decision, which
	// differs while it is being applied; Fault why networking on does not
	// listen.
	Network Network
	Decided Network
	Fault   string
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
	// Listening: the writer is an agent of this machine with an inbox wait
	// open now (D117).
	Listening bool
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
				out[r.ID] = append(out[r.ID], WriterView{Agent: x.agent(w.Agent, w.Node), Node: w.Node, Last: w.Last,
					Listening: w.Node == s.m.ID && s.board.Listening(w.Agent)})
			}
		}
		return nil
	})
	return out, err
}

// Status gathers rooms, agents and peers.
func (s *Surface) Status(ctx context.Context) (StatusView, error) {
	return s.status(ctx, false)
}

// PeerStatus gathers the roster without file, permission or fork diagnostics.
func (s *Surface) PeerStatus(ctx context.Context) (StatusView, error) {
	return s.status(ctx, true)
}

func (s *Surface) status(ctx context.Context, peersOnly bool) (StatusView, error) {
	rooms, err := s.r.List(ctx)
	if err != nil {
		return StatusView{}, err
	}
	return s.statusForRooms(ctx, rooms, peersOnly)
}

// PageStatusView groups the console data derived from the same pending
// requests, including the cards in creation order across all rooms.
type PageStatusView struct {
	Status   StatusView
	Alerts   []Alert
	Requests []RequestView
}

// PageStatus builds room alerts before status fills in display names and
// moves the local room first. Approval text uses names recorded in the log.
func (s *Surface) PageStatus(ctx context.Context, questions []Entry) (PageStatusView, error) {
	pending, err := s.r.Requests(ctx)
	if err != nil {
		return PageStatusView{}, err
	}
	rooms, pending, err := s.r.listWithRequests(pending)
	if err != nil {
		return PageStatusView{}, err
	}
	alerts, err := s.roomAlerts(ctx, rooms)
	if err != nil {
		return PageStatusView{}, err
	}
	st, err := s.statusForRooms(ctx, rooms, false)
	if err != nil {
		return PageStatusView{}, err
	}
	requests, err := s.requestViews(ctx, pending)
	if err != nil {
		return PageStatusView{}, err
	}
	return PageStatusView{Status: st, Alerts: s.appendAlerts(alerts, st.Allowances, st.Fault, questions), Requests: requests}, nil
}

func (s *Surface) statusForRooms(ctx context.Context, rooms []RoomInfo, peersOnly bool) (StatusView, error) {
	s.named(ctx, rooms)
	sort.SliceStable(rooms, func(i, j int) bool { return rooms[i].ID == s.local && rooms[j].ID != s.local })
	ids, err := s.ids(ctx, nil)
	if err != nil {
		return StatusView{}, err
	}
	var agents []store.Agent
	var omitted int
	if peersOnly {
		agents, omitted, err = s.m.st.LatestAgents(ctx, MaxPeerAgents)
	} else {
		agents, err = s.Agents(ctx)
	}
	if err != nil {
		return StatusView{}, err
	}
	for i := range agents {
		agents[i].Listening = s.board.Listening(agents[i].Label)
	}
	peers, err := s.peers(ctx, rooms, peersOnly)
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
	out := StatusView{Node: s.m.ID, Name: s.name, Human: ids.agent(HumanLabel, s.m.ID), Shared: ids.shared, Local: s.local, Rooms: rooms,
		Agents: agents, AgentsOmitted: omitted, Peers: peers, Waiting: waiting, Network: s.net, Decided: decided, Writers: writers, Quarantined: s.r.Quarantined()}
	if peersOnly {
		return out, nil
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
	out.Allowances, out.RecordForks = allowances, forks
	out.Fault, out.Levels, out.Reach = s.fault(), levels, s.ReachNow()
	out.Files, out.RoomFiles = files, roomFiles
	return out, nil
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

func (s *Surface) peers(ctx context.Context, rooms []RoomInfo, peersOnly bool) ([]PeerView, error) {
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
		var joined map[string]time.Time
		if !peersOnly {
			now := s.m.now()
			joined, err = rd.ConfirmedJoins(now.Add(-RecentlyAdmittedFor), now, ActionAdmit, ActionAdmitAdmin, ActionRejoin)
			if err != nil {
				return err
			}
		}
		for _, r := range rooms {
			for _, m := range r.Members {
				if m.Node == s.m.ID {
					continue
				}
				p := byNode[m.Node]
				if p == nil {
					p = &PeerView{Node: m.Node, Name: m.Name, LastHeard: heard[m.Node], WaitsConfirm: waiting[m.Node]}
					if p.LastHeard.IsZero() {
						p.Joined = joined[m.Node]
					}
					if !peersOnly && s.book != nil {
						p.Addrs, p.Held = s.book.Addrs(m.Node), s.book.Held(m.Node)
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
	return out, err
}

// Alerts lists what waits for a person; with wait, it waits up to wait for
// something when nothing waits now.
func (s *Surface) Alerts(ctx context.Context, wait time.Duration) ([]Alert, error) {
	if wait < 0 || wait > MaxWait {
		return nil, userErr("wait is 0 to 120 seconds")
	}
	deadline := time.Now().Add(wait)
	for {
		wake := s.m.wakes.wait(everyRoom)
		qs, err := s.Questions(ctx)
		if err != nil {
			return nil, err
		}
		rooms, err := s.r.List(ctx)
		if err != nil {
			return nil, err
		}
		as, err := s.roomAlerts(ctx, rooms)
		if err != nil {
			return nil, err
		}
		vs, err := s.shownAllowances(ctx)
		if err != nil {
			return nil, err
		}
		as = s.appendAlerts(as, vs, s.fault(), qs)
		if len(as) > 0 || wait == 0 {
			return as, nil
		}
		if !waitUntil(ctx, wake, deadline, nil) {
			return as, ctx.Err()
		}
	}
}

func (s *Surface) roomAlerts(ctx context.Context, rooms []RoomInfo) ([]Alert, error) {
	as, err := s.r.alertsForRooms(ctx, rooms)
	if err != nil {
		return nil, err
	}
	for _, r := range rooms {
		if s.mayBeRemoved(r) {
			as = append(as, Alert{Kind: AlertRemoved, Room: r.ID, Text: "room " + Isolate(EscapeDisplay(r.Label)) + ": " + MaybeRemovedText})
		}
	}
	return as, nil
}

// A reply alone does not raise an alert.
func (s *Surface) appendAlerts(as []Alert, vs []AllowanceView, f string, qs []Entry) []Alert {
	as = append(as, allowanceAlerts(vs)...)
	if f != "" && s.net.State == NetworkOn {
		as = append(as, Alert{Kind: AlertNetwork, Text: "networking is on, " + f})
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
	return as
}
