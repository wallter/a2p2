package node

// Unread: what an agent has not read, for the hooks, marking nothing seen.

import (
	"context"
	"strings"
)

// UnreadView is the cheap summary for hooks (U4): counts per room and,
// when asked, first lines. It never marks anything seen.
type UnreadView struct {
	Agent         string
	Count         int
	FileDecisions int // included in Count, with no incoming writer
	// From: agent ids of the writers of what the entries show (Writer:
	// the editor when another agent of the author's machine changed the
	// message), first seen first.
	From []string
	// FromHere are the ids in From whose author is this machine, by the
	// full key (Entry.Here).
	FromHere []string
	Rooms    []RoomCount
	First    []FirstLine
}

// RoomCount is the unread count of one room.
type RoomCount struct {
	Room  string
	Label string
	Count int
}

// FirstLine is an unread message's first line, clipped. From is the
// message's author, ChangedBy and Edited as in Entry: the line is
// ChangedBy's text when it is set.
type FirstLine struct {
	ID        string
	Room      string
	From      string
	ChangedBy string
	Edited    bool
	Here      bool // the author is this machine (Entry.Here)
	IDShared  bool // the author's short id is another known machine's too
	IDsFull   bool // its short id would not resolve (Entry.IDsFull)
	Line      string
}

// Unread summarises agent's unread entries in room, or in every room when
// room is "", without marking any seen; lines asks for first lines too,
// at most maxFirstLines of the rooms counted.
func (s *Surface) Unread(ctx context.Context, agent, room string, lines bool) (UnreadView, error) {
	label, err := s.label(agent)
	if err != nil {
		return UnreadView{}, err
	}
	rs, err := s.levelRooms(ctx, room)
	if err != nil {
		return UnreadView{}, err
	}
	u := UnreadView{Agent: agent}
	// Deduplicate by full machine key before deciding which keys can
	// be shortened. Even an addressee outside the preview can collide.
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
		// A local file decision has no incoming writer. Count it without
		// naming the requesting agent as a sender in the hook.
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
		count, _, err := s.m.summarizeInbox(ctx, r.ID, label, collect)
		if err != nil {
			return UnreadView{}, err
		}
		if count > 0 {
			u.Count += count
			u.Rooms = append(u.Rooms, RoomCount{Room: r.ID, Label: r.Label, Count: count})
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

// previewLines keeps the first ten entries in round-robin order while
// reading one room at a time. Round zero is each room's first unread
// entry. Ties stay in room order, so trimming the tail for max_bytes
// preserves coverage. Storage is independent of the number of rooms.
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

// firstLineOf is shared by hook previews and file confirmations.
// Stop before decoding a long remainder or retaining the whole body.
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
