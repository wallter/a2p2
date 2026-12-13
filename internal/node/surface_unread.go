package node

// Unread: what an agent has not read, for the hooks, marking nothing seen.

import (
	"context"
	"strings"
	"unicode/utf8"
)

// UnreadView is the cheap summary for hooks (U4): counts per room and,
// when asked, first lines. It never marks anything seen.
type UnreadView struct {
	Agent string
	Count int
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
	Here      bool   // the author is this machine (Entry.Here)
	Relay     string // the author is a reserved relay (Entry.Relay)
	IDShared  bool   // the author's short id is another known machine's too
	IDsFull   bool   // its short id would not resolve (Entry.IDsFull)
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
	byRoom := make([][]Entry, len(rs))
	var all []Entry
	for i, r := range rs {
		v, err := s.m.Inbox(ctx, r.ID, label)
		if err != nil {
			return UnreadView{}, err
		}
		byRoom[i] = v.Entries
		all = append(all, v.Entries...)
	}
	// One snapshot of the memberships for every room's entries.
	x, err := s.ids(ctx, entryNodes(all))
	if err != nil {
		return UnreadView{}, err
	}
	shown, err := s.roomLabels(ctx)
	if err != nil {
		return UnreadView{}, err
	}
	seen := map[string]bool{}
	var firsts []Entry // the entries of u.First, in order
	for i, r := range rs {
		es := s.markWith(x, byRoom[i])
		if len(es) == 0 {
			continue
		}
		u.Count += len(es)
		u.Rooms = append(u.Rooms, RoomCount{Room: r.ID, Label: shown[r.ID], Count: len(es)})
		for _, e := range es {
			if lines && len(u.First) < maxFirstLines {
				firsts = append(firsts, e)
			}
			// The sender named is the writer of what the entry shows: the
			// editor of a message another agent of its machine changed,
			// which is on the author's machine, so Here is the author's.
			if w := e.Writer(); !seen[w] {
				seen[w] = true
				u.From = append(u.From, w)
				if e.Here {
					u.FromHere = append(u.FromHere, w)
				}
			}
			if lines && len(u.First) < maxFirstLines {
				u.First = append(u.First, FirstLine{ID: e.ID, Room: r.ID, From: e.From, ChangedBy: e.ChangedBy, Edited: e.Edited,
					Here: e.Here, IDShared: e.IDShared, Line: firstLine(e)})
			}
		}
	}
	// Relay marks only for the first lines returned: a count reads none.
	if firsts, err = s.markRelays(ctx, firsts); err != nil {
		return UnreadView{}, err
	}
	for i := range firsts {
		u.First[i].Relay = firsts[i].Relay
	}
	if len(u.First) > 0 {
		es := make([]Entry, len(u.First))
		for i, f := range u.First {
			es[i].ID = f.ID
		}
		if err := s.markShortShared(ctx, es); err != nil {
			return UnreadView{}, err
		}
		for i := range es {
			u.First[i].IDsFull = es[i].IDsFull
		}
	}
	return u, nil
}

func firstLine(e Entry) string {
	if e.Kind != EntryMessage {
		return "(" + e.Kind + ")"
	}
	line, _, _ := strings.Cut(e.Text, "\n")
	if utf8.RuneCountInString(line) > firstLineRunes {
		line = string([]rune(line)[:firstLineRunes]) + "..."
	}
	return line
}
