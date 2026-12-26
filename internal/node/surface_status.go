// The report behind status, doctor and the list of peers: what it says, and how
// it is gathered from the rooms and the agents.

package node

import (
	"context"
	"slices"
	"sort"
	"time"

	"github.com/wallter/a2p2/internal/grants"
	"github.com/wallter/a2p2/internal/store"
)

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

func (s *Surface) Status(ctx context.Context) (StatusView, error) {
	report, err := s.r.report(ctx)
	if err != nil {
		return StatusView{}, err
	}
	st, err := s.statusForRooms(ctx, report, fullStatus)
	if err != nil {
		return StatusView{}, err
	}
	page, err := s.LookAtPage(ctx, "")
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

type statusMode uint8

const (
	fullStatus statusMode = iota
	peerStatus
	consoleStatus
)

func (s *Surface) statusForRooms(ctx context.Context, report roomReport, mode statusMode) (StatusView, error) {
	peersOnly := mode == peerStatus
	rooms := report.rooms
	s.named(rooms)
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

func (s *Surface) named(rooms []RoomInfo) {
	for i := range rooms {
		rooms[i].MayBeRemoved = s.mayBeRemoved(rooms[i])
		for k := range rooms[i].Members {
			m := &rooms[i].Members[k]
			if m.Name == "" && m.Node == s.m.ID {
				m.Name = s.name
			}
		}
	}
}

// TryStorage writes to the disk, for doctor: what fails stands in Status.
func (s *Surface) TryStorage(ctx context.Context) { s.m.st.TryWrite(ctx, true) }
