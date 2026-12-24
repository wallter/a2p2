package node

import (
	"context"
	"strings"
)

type UnreadView struct {
	Agent         string
	Count         int
	ToYou         int // how many of Count are for the agent itself
	FileDecisions int

	From []string

	FromHere []string
	Rooms    []RoomCount
	First    []FirstLine
}

type RoomCount struct {
	Room  string
	Label string
	Count int
	ToYou int
}

type FirstLine struct {
	ID        string
	Room      string
	From      string
	ChangedBy string
	Edited    bool
	Here      bool
	IDShared  bool
	IDsFull   bool
	Line      string
}

// Unread counts the agent's unread mail.
func (s *Surface) Unread(ctx context.Context, agent, room string, lines bool) (UnreadView, error) {
	return s.unread(ctx, agent, room, lines, false)
}

// HookUnread counts what a hook announces: mail that wakes the agent and that
// no wait has printed for it.
func (s *Surface) HookUnread(ctx context.Context, agent, room string, lines bool) (UnreadView, error) {
	return s.unread(ctx, agent, room, lines, true)
}

func (s *Surface) unread(ctx context.Context, agent, room string, lines, hook bool) (UnreadView, error) {
	label, err := s.label(agent)
	if err != nil {
		return UnreadView{}, err
	}
	rs, err := s.rooms(ctx, room)
	if err != nil {
		return UnreadView{}, err
	}
	u := UnreadView{Agent: agent}
	var look *waitLook
	if hook {
		look = &waitLook{wait: s.board.hooksSilent(label)}
	}

	type writer struct{ label, node string }
	var writers []writer
	seen := map[writer]bool{}
	nodes := map[string]bool{}
	var previews previewLines
	var round int
	collect := func(e Entry) {
		nodes[e.FromNode] = true
		for _, a := range e.To {
			nodes[a.Node] = true
		}

		if e.Kind == EntryRequest {
			u.FileDecisions++
		} else {
			name, _, _ := strings.Cut(e.Writer(), "@")
			w := writer{name, e.FromNode}
			if !seen[w] {
				seen[w] = true
				writers = append(writers, w)
			}
		}
		if lines && round < maxFirstLines {
			previews.add(e, round)
			round++
		}
	}
	for _, r := range rs {
		round = 0
		n, _, err := s.m.summarizeInbox(ctx, r.ID, label, look, collect, nil)
		if err != nil {
			return UnreadView{}, err
		}
		if n.unread > 0 {
			u.Count += n.unread
			u.ToYou += n.toYou
			u.Rooms = append(u.Rooms, RoomCount{Room: r.ID, Label: r.Label, Count: n.unread, ToYou: n.toYou})
		}
	}
	if u.Count == 0 {
		return u, nil
	}
	extra := make([]string, 0, len(nodes))
	for node := range nodes {
		extra = append(extra, node)
	}
	x, err := s.ids(ctx, extra)
	if err != nil {
		return UnreadView{}, err
	}
	for _, w := range writers {
		id := x.agent(w.label, w.node)
		u.From = append(u.From, id)
		if w.node == s.m.ID {
			u.FromHere = append(u.FromHere, id)
		}
	}
	if err := s.markShortShared(ctx, previews.entries); err != nil {
		return UnreadView{}, err
	}
	for _, e := range s.markWith(x, previews.entries) {
		u.First = append(u.First, FirstLine{ID: e.ID, Room: e.Room, From: e.From, ChangedBy: e.ChangedBy, Edited: e.Edited,
			Here: e.Here, IDShared: e.IDShared, IDsFull: e.IDsFull, Line: e.Text})
	}
	return u, nil
}

type previewLines struct {
	entries []Entry
	rounds  [maxFirstLines]int
}

func (p *previewLines) add(e Entry, round int) {
	i := len(p.entries)
	for i > 0 && p.rounds[i-1] > round {
		i--
	}
	if i == maxFirstLines {
		return
	}
	if len(p.entries) < maxFirstLines {
		p.entries = append(p.entries, Entry{})
	}
	copy(p.rounds[i+1:], p.rounds[i:])
	copy(p.entries[i+1:], p.entries[i:])
	p.rounds[i] = round
	p.entries[i] = Entry{ID: e.ID, Room: e.Room, From: e.From, FromNode: e.FromNode,
		ChangedBy: e.ChangedBy, Edited: e.Edited, To: e.To, Text: firstLine(e)}
}

func firstLine(e Entry) string {
	if e.Kind == EntryRequest {
		return "(files " + e.RequestState + ")"
	}
	if e.Kind != EntryMessage {
		return "(" + e.Kind + ")"
	}
	return firstLineOf(e.Text)
}

func firstLineOf(text string) string {
	n := 0
	for i, r := range text {
		if r == '\n' {
			return strings.Clone(text[:i])
		}
		if n == firstLineRunes {
			return text[:i] + "..."
		}
		n++
	}
	return text
}
