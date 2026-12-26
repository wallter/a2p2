package node

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/grants"
	"github.com/wallter/a2p2/internal/store"
)

const RecentlyAdmittedFor = 10 * time.Minute

type PeerView struct {
	Node  string
	Name  string
	Addrs []string

	Held []addrbook.HeldAddr

	Mismatches []addrbook.Mismatch
	// OtherVersion: its wire version does not fit this machine's, so no messages pass.
	OtherVersion bool

	LastHeard time.Time

	Joined time.Time

	WaitsConfirm bool

	NoAnswer *NoAnswer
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
	Peers         []PeerView

	Waiting   int          // requests
	Questions int          // that wait for the person's answer
	Joining   []store.Join // the oldest unanswered one of each room, and joins that failed

	Network Network
	Decided Network
	Fault   string
	Storage *store.Fault
	Clock   []string // ClockTexts

	Writers map[string][]WriterView

	Levels []store.AgentLevel

	Reach Reach

	Files     FilesUsage
	RoomFiles map[string]RoomFilesView

	Quarantined []Quarantine

	RecordForks map[string]int

	Allowances []AllowanceView
	Grants     []grants.View
	listed     []store.Agent // every agent, for PeerStatus
}

type WriterView struct {
	Agent string
	Node  string
	Last  time.Time

	Listening bool

	// Inactive is a writer AgentActive leaves out of a list by default.
	Inactive bool
}

const maxWriters = 64

func (s *Surface) writers(ctx context.Context, rooms []RoomInfo, lastUse map[string]time.Time, address func(string, string) string) (map[string][]WriterView, error) {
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
					if t := lastUse[w.Agent]; t.After(last) {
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
	return s.writers(ctx, rooms, lastUses(agents), ids.agent)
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
	writers, err := s.writers(ctx, []RoomInfo{info}, lastUses(agents), func(label, node string) string {
		return label + "@" + node
	})
	if err != nil {
		return nil, err
	}
	// The page's state leaves out the agents not active: this list has them, so
	// that one can be picked by typing its name.
	return s.withHidden(writers[id], agents), nil
}

func (s *Surface) Status(ctx context.Context) (StatusView, error) {
	report, err := s.r.report(ctx)
	if err != nil {
		return StatusView{}, err
	}
	st, err := s.statusForRooms(ctx, report, fullStatus)
	if err != nil {
		return StatusView{}, err
	}
	page, err := s.LookAtPage(ctx, nil, "")
	for _, q := range page.Questions {
		if Asks(q) {
			st.Questions++
		}
	}
	return st, err
}

// PeerStatus is what peers shows the agent caller.
func (s *Surface) PeerStatus(ctx context.Context, caller string) (StatusView, error) {
	rooms, err := s.r.List(ctx)
	if err != nil {
		return StatusView{}, err
	}
	st, err := s.statusForRooms(ctx, roomReport{rooms: rooms}, peerStatus)
	if err != nil {
		return StatusView{}, err
	}
	return st, s.quietStatus(ctx, st.Rooms, st.listed, nil, caller)
}

type PageStatusView struct {
	RoomActivity map[string]int64
	RoomVersions map[string]string
	Status       StatusView
	Alerts       []Alert // PageAlerts
	Requests     []RequestView
}

func (s *Surface) PageStatus(ctx context.Context) (PageStatusView, error) {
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
	alerts, err := s.pageAlerts(ctx, report)
	if err != nil {
		return PageStatusView{}, err
	}
	st, err := s.statusForRooms(ctx, report, consoleStatus)
	if err != nil {
		return PageStatusView{}, err
	}
	// The page asks every few seconds: it gets the short list.
	st.Agents, st.Levels, st.AgentsOmitted = ShortList(st.Agents, st.Levels, s.m.now())
	requests, err := s.requestViews(ctx, pending)
	if err != nil {
		return PageStatusView{}, err
	}
	activity, err := s.RoomActivity(ctx)
	if err != nil {
		return PageStatusView{}, err
	}
	versions, err := s.RoomVersions(ctx, slices.Collect(maps.Keys(activity)))
	if err != nil {
		return PageStatusView{}, err
	}
	return PageStatusView{RoomActivity: activity, RoomVersions: versions, Status: st, Alerts: alerts, Requests: requests}, nil
}

// PageAlerts are the alerts that a page has no card for: requests, questions and
// permissions it draws from their own lists. Every other alert is among them.
func (s *Surface) PageAlerts(ctx context.Context) ([]Alert, error) {
	report, err := s.r.report(ctx)
	if err != nil {
		return nil, err
	}
	return s.pageAlerts(ctx, report)
}

func (s *Surface) pageAlerts(ctx context.Context, report roomReport) ([]Alert, error) {
	as, err := s.roomAlerts(ctx, report)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(s.appendAlerts(as, nil, nil, s.fault(), nil), func(a Alert) bool { return a.Kind == AlertRequest }), nil
}

// HistoryVersion is another text once a message, a room or a request may have
// changed. It begins anew with each start of the daemon.
func (s *Surface) HistoryVersion(ctx context.Context) (string, error) {
	version := s.m.st.InboxChanges()
	expired, err := s.m.st.ExpiredCreations(ctx, s.m.now())
	var last int64
	for _, at := range expired {
		last = max(last, at)
	}
	return fmt.Sprintf("%d/%d", version, last), err
}

// RoomVersions gives for each of rooms another text once its messages may look
// different: a message, an edit, a withdrawal, a mark, a file, a name or the end of
// a text. What an agent read or a message elsewhere changes none.
func (s *Surface) RoomVersions(ctx context.Context, rooms []string) (map[string]string, error) {
	expired, err := s.m.st.ExpiredCreations(ctx, s.m.now())
	out := make(map[string]string, len(rooms))
	for _, id := range rooms {
		out[id] = fmt.Sprintf("%d/%d", s.m.st.RoomVersion(id), expired[id])
	}
	return out, err
}

// RoomActivity is the time of the newest message of each room.
func (s *Surface) RoomActivity(ctx context.Context) (map[string]int64, error) {
	return s.m.st.RoomActivity(ctx)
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
	agents, err := s.Agents(ctx)
	if err != nil {
		return StatusView{}, err
	}
	for i := range agents {
		agents[i].Listening = s.board.Listening(agents[i].Label)
	}
	all := agents
	var omitted int
	if peersOnly {
		agents = latestAgents(all, MaxPeerAgents)
		// A wait left open for days, and the person, are listed however
		// long ago they last called.
		for _, a := range all {
			if (a.Listening || IsPerson(a.Label)) && !slices.ContainsFunc(agents, func(b store.Agent) bool { return b.ID == a.ID }) {
				a.Cwd = ""
				agents = append(agents, a)
			}
		}
		omitted = len(all) - len(agents)
	}
	var lastUse map[string]time.Time
	if mode != consoleStatus {
		lastUse = lastUses(all)
	}
	peers, err := s.peers(ctx, rooms, peersOnly)
	if err != nil {
		return StatusView{}, err
	}

	var writers map[string][]WriterView
	if mode != consoleStatus {
		writers, err = s.writers(ctx, rooms, lastUse, ids.agent)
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
		Agents: agents, AgentsOmitted: omitted, Peers: peers, Waiting: waiting, Network: s.net, Decided: decided, Writers: writers, Quarantined: s.r.Quarantined()}
	if peersOnly {
		out.listed = all
		return out, nil
	}
	if out.Joining, err = s.joining(ctx, rooms); err != nil {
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
	if mode != consoleStatus {
		if err := s.quietStatus(ctx, rooms, all, forks, ""); err != nil {
			return StatusView{}, err
		}
	}
	if out.Grants, err = s.grants.Shown(ctx); err != nil {
		return StatusView{}, err
	}
	out.Allowances, out.RecordForks = allowances, forks
	out.Fault, out.Levels, out.Reach = s.fault(), levels, s.ReachNow()
	out.Storage, out.Clock = s.m.st.TryWrite(ctx, false), s.r.ClockTexts()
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
			case ActionAdmit, ActionAdmitAdmin:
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
			contact, err := rd.RoomContact()
			if err != nil {
				return err
			}
			for i := range rooms {
				rooms[i].AloneSince = s.aloneSince(rooms[i].ID, contact)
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
					if s.book != nil {
						p.OtherVersion = s.book.HasOtherVersion(m.Node)
					}
					if !peersOnly && s.book != nil {
						p.Addrs, p.Held = s.book.Addrs(m.Node), s.book.Held(m.Node)
						p.Mismatches = s.book.Mismatches(m.Node, s.m.now(), QuietAfter)
						p.NoAnswer = s.noAnswer(m.Node, m.Name, rooms, p.LastHeard)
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

// TryStorage writes to the disk, for doctor: what fails stands in Status.
func (s *Surface) TryStorage(ctx context.Context) { s.m.st.TryWrite(ctx, true) }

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
		gs, err := s.grants.Shown(ctx)
		if err != nil {
			return nil, err
		}
		as = s.appendAlerts(as, vs, gs, s.fault(), qs)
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
	if f := s.m.st.TryWrite(ctx, false); f != nil {
		as = append(as, Alert{Kind: AlertStorage, Text: f.What() + ". " + f.Do(), Since: f.Since})
	}
	for _, r := range report.rooms {
		if s.mayBeRemoved(r) {
			as = append(as, Alert{Kind: AlertRemoved, Room: r.ID, Text: "room " + display.Isolate(display.EscapeDisplay(r.Label)) + ": " + MaybeRemovedText})
		}
	}
	return as, nil
}

func (s *Surface) appendAlerts(as []Alert, vs []AllowanceView, gs []grants.View, f string, qs []Entry) []Alert {
	as = append(as, allowanceAlerts(vs)...)
	as = append(as, grantAlerts(gs)...)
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
