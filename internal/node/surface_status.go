package node

import (
	"context"
	"github.com/wallter/a2p2/internal/display"
	"slices"
	"sort"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

const RecentlyAdmittedFor = 10 * time.Minute

type PeerView struct {
	Node  string
	Name  string
	Addrs []string

	Held []HeldAddr

	Mismatches []AddrMismatch

	LastHeard time.Time

	Joined time.Time

	WaitsConfirm bool
}

type StatusView struct {
	Node  string
	Name  string
	Human string

	Shared        map[string]bool
	Local         string
	Rooms         []RoomInfo
	Agents        []store.Agent
	AgentsOmitted int
	// IdleWithMail names the agents of this machine that are not active and
	// have mail waiting: a list that leaves them out says so.
	IdleWithMail []string
	Peers        []PeerView

	Waiting int

	Network Network
	Decided Network
	Fault   string

	Writers map[string][]WriterView

	Levels []store.AgentLevel

	Reach Reach

	Files     FilesUsage
	RoomFiles map[string]RoomFilesView

	Quarantined []Quarantine

	RecordForks map[string]int

	Allowances []AllowanceView
}

type WriterView struct {
	Agent string
	Node  string
	Last  time.Time

	Listening bool

	// Inactive is a writer AgentActive leaves out of a list by default, and
	// MailWaiting one of those, of this machine, that has mail waiting.
	Inactive    bool
	MailWaiting bool
}

const maxWriters = 64

func (s *Surface) writers(ctx context.Context, rooms []RoomInfo, here roster, address func(string, string) string) (map[string][]WriterView, error) {
	now := s.m.now()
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
				x := WriterView{Agent: address(w.Agent, w.Node), Node: w.Node, Last: w.Last}
				last := w.Last
				if w.Node == s.m.ID {
					x.Listening = s.board.Listening(w.Agent)
					x.MailWaiting = here.waiting[w.Agent]
					if t := here.last[w.Agent]; t.After(last) {
						last = t
					}
				}
				x.Inactive = !IsPerson(w.Agent) && !AgentActive(last, x.Listening, now)
				out[r.ID] = append(out[r.ID], x)
			}
		}
		return nil
	})
	return out, err
}

func (s *Surface) RoomWriters(ctx context.Context, rooms []RoomInfo) (map[string][]WriterView, error) {
	var nodes []string
	for _, r := range rooms {
		for _, m := range r.Members {
			nodes = append(nodes, m.Node)
		}
	}
	ids, err := s.ids(ctx, nodes)
	if err != nil {
		return nil, err
	}
	agents, err := s.Agents(ctx)
	if err != nil {
		return nil, err
	}
	here, err := s.roster(ctx, agents, rooms)
	if err != nil {
		return nil, err
	}
	return s.writers(ctx, rooms, here, ids.agent)
}

func (s *Surface) PageWriters(ctx context.Context, room string) ([]WriterView, error) {
	id, err := s.ResolveRoom(ctx, room)
	if err != nil {
		return nil, err
	}
	info, err := s.r.roomInfo(id)
	if err != nil {
		return nil, err
	}
	agents, err := s.Agents(ctx)
	if err != nil {
		return nil, err
	}
	// The page shows no waiting mail, so it is not looked for.
	writers, err := s.writers(ctx, []RoomInfo{info}, lastUses(agents), func(label, node string) string {
		return label + "@" + node
	})
	return writers[id], err
}

func (s *Surface) Status(ctx context.Context) (StatusView, error) {
	report, err := s.r.report(ctx)
	if err != nil {
		return StatusView{}, err
	}
	return s.statusForRooms(ctx, report, fullStatus)
}

func (s *Surface) PeerStatus(ctx context.Context) (StatusView, error) {
	rooms, err := s.r.List(ctx)
	if err != nil {
		return StatusView{}, err
	}
	return s.statusForRooms(ctx, roomReport{rooms: rooms}, peerStatus)
}

type PageStatusView struct {
	HistoryVersion int64
	ExpiredThrough int64
	Status         StatusView
	Alerts         []Alert
	Requests       []RequestView
}

func (s *Surface) PageStatus(ctx context.Context, questions []Entry) (PageStatusView, error) {
	pending, err := s.r.Requests(ctx)
	if err != nil {
		return PageStatusView{}, err
	}
	rooms, pending, err := s.r.listWithRequests(pending)
	if err != nil {
		return PageStatusView{}, err
	}
	report, err := s.r.reportForRooms(ctx, rooms)
	if err != nil {
		return PageStatusView{}, err
	}
	alerts, err := s.roomAlerts(ctx, report)
	if err != nil {
		return PageStatusView{}, err
	}
	st, err := s.statusForRooms(ctx, report, consoleStatus)
	if err != nil {
		return PageStatusView{}, err
	}
	requests, err := s.requestViews(ctx, pending)
	if err != nil {
		return PageStatusView{}, err
	}
	version := s.m.st.InboxChanges()
	expired, err := s.m.st.LatestExpiredCreation(ctx, s.m.now())
	if err != nil {
		return PageStatusView{}, err
	}
	return PageStatusView{HistoryVersion: version, ExpiredThrough: expired, Status: st, Alerts: s.appendAlerts(alerts, st.Allowances, st.Fault, questions), Requests: requests}, nil
}

type statusMode uint8

const (
	fullStatus statusMode = iota
	peerStatus
	consoleStatus
)

func (s *Surface) statusForRooms(ctx context.Context, report roomReport, mode statusMode) (StatusView, error) {
	peersOnly := mode == peerStatus
	rooms := report.rooms
	s.named(ctx, rooms)
	sort.SliceStable(rooms, func(i, j int) bool { return rooms[i].ID == s.local && rooms[j].ID != s.local })
	ids := report.machineIDs(s.r, nil)
	var err error
	var agents []store.Agent
	var omitted int
	var here roster
	var withMail []string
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
	if mode != consoleStatus {
		all := agents
		if peersOnly {
			if all, err = s.Agents(ctx); err != nil {
				return StatusView{}, err
			}
			// A wait left open for days, and the person, are listed however
			// long ago they last called.
			for _, a := range all {
				a.Listening = s.board.Listening(a.Label)
				if (a.Listening || IsPerson(a.Label)) && !slices.ContainsFunc(agents, func(b store.Agent) bool { return b.ID == a.ID }) {
					agents = append(agents, a)
					omitted--
				}
			}
		}
		if here, err = s.roster(ctx, all, rooms); err != nil {
			return StatusView{}, err
		}
		for _, a := range all {
			if here.waiting[a.Label] {
				withMail = append(withMail, ids.agent(a.Label, s.m.ID))
			}
		}
	}
	peers, err := s.peers(ctx, rooms, peersOnly)
	if err != nil {
		return StatusView{}, err
	}

	var writers map[string][]WriterView
	if mode != consoleStatus {
		writers, err = s.writers(ctx, rooms, here, ids.agent)
		if err != nil {
			return StatusView{}, err
		}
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
		Agents: agents, AgentsOmitted: omitted, IdleWithMail: withMail, Peers: peers, Waiting: waiting, Network: s.net, Decided: decided, Writers: writers, Quarantined: s.r.Quarantined()}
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
	forks := make(map[string]int, len(report.forks))
	for id, authors := range report.forks {
		for _, a := range authors {
			forks[id] += a.Positions
		}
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
						p.Mismatches = s.book.Mismatches(m.Node, s.m.now())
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

func (s *Surface) Alerts(ctx context.Context, wait time.Duration) ([]Alert, error) {
	if wait < 0 || wait > MaxWait {
		return nil, userErr("wait is 0 to 120 seconds")
	}
	deadline := time.Now().Add(wait)
	// The questions are all that needs the unread mail walked, so an idle wait
	// keeps them; faults, reports and allowances are asked at every turn.
	var memo PageMemo
	for {
		wake := s.m.wakes.wait(everyRoom)
		page, err := s.LookAtPage(ctx, &memo, "")
		if err != nil {
			return nil, err
		}
		qs := page.Questions
		report, err := s.r.report(ctx)
		if err != nil {
			return nil, err
		}
		as, err := s.roomAlerts(ctx, report)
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

func (s *Surface) roomAlerts(ctx context.Context, report roomReport) ([]Alert, error) {
	as, err := s.r.alertsForRooms(ctx, report)
	if err != nil {
		return nil, err
	}
	for _, r := range report.rooms {
		if s.mayBeRemoved(r) {
			as = append(as, Alert{Kind: AlertRemoved, Room: r.ID, Text: "room " + display.Isolate(display.EscapeDisplay(r.Label)) + ": " + MaybeRemovedText})
		}
	}
	return as, nil
}

func (s *Surface) appendAlerts(as []Alert, vs []AllowanceView, f string, qs []Entry) []Alert {
	as = append(as, allowanceAlerts(vs)...)
	if f != "" && s.net.State == NetworkOn {
		as = append(as, Alert{Kind: AlertNetwork, Text: "networking is on, " + f})
	}
	for _, q := range qs {
		if !Asks(q) {
			continue
		}
		who := display.EscapeDisplay(q.From)
		if m := AuthorMark(q.From, q.Here); m != "" {
			who += " [" + m + "]"
		}
		if q.Edited {
			who += " [edited]"
		}
		if c := ChangedWords(q.ChangedBy, q.Here); c != "" {
			who += " [" + c + "]"
		}
		as = append(as, Alert{Kind: AlertQuestion, ID: q.ID, Room: q.Room, Since: q.Created, Text: who + " asks: " + display.EscapeDisplayText(q.Text)})
	}
	return as
}
