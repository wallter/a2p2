package node

// The mark of `a2p2 wait` (D118): the newest message a wait already reported.
//
// Responsibility: let a re-armed wait ignore mail an earlier wait reported.
// Interface: InboxOpts.Mark, InboxView.Newest.
// Invariants: in memory only, so a daemon restart forgets it (the first
// wait afterwards may report old unread mail once); it marks nothing seen
// and keeps no receipt. A wait checks the mark and advances it in one
// locked step (advance): if another wait moved it during the look, the look
// is made again; it never moves backwards, and a refused request advances
// nothing.
// Knobs: MaxReportedMarks.

import (
	"encoding/json"
	"slices"
	"sync"
)

// MaxReportedMarks is the most marks kept; the oldest advanced goes first.
const MaxReportedMarks = 1024

// reportedMarks maps a reportedKey to the position of the newest message reported.
type reportedMarks struct {
	mu   sync.Mutex
	m    map[string]reportedMark
	tick uint64
}

type reportedMark struct {
	pos Entry
	at  uint64
}

// reportedKey names one wait: the label, the room and the resolved filters
// as sets, so that equivalent filters share a mark and a wait on one sender
// does not hide another's mail from a wait on all.
func reportedKey(label, room string, f inboxFilter) string {
	var from []string
	for _, x := range f.from {
		from = append(from, x.label+"@"+x.node)
	}
	first := slices.Clone(f.first)
	slices.Sort(from)
	slices.Sort(first)
	b, _ := json.Marshal([]any{label, room, slices.Compact(from), slices.Compact(first)})
	return string(b)
}

// withReported narrows f to messages after the mark of key (the later of
// it and f's own after) and returns the mark it used, nil when there is none.
func (s *Surface) withReported(f inboxFilter, key string) (inboxFilter, *Entry) {
	f.only = true
	s.reported.mu.Lock()
	defer s.reported.mu.Unlock()
	mk, ok := s.reported.m[key]
	if !ok {
		return f, nil
	}
	a := mk.pos
	if f.after == nil || entryBefore(*f.after, a) {
		f.after = &a
	}
	return f, &a
}

// advance moves the mark of key to newest if it is still seen, the mark the
// look used (nil: none); false means another wait moved it and the look must be made again.
func (s *Surface) advance(key string, seen, newest *Entry) bool {
	s.reported.mu.Lock()
	defer s.reported.mu.Unlock()
	cur, ok := s.reported.m[key]
	if ok != (seen != nil) || ok && cur.pos.ID != seen.ID {
		return false
	}
	if ok && !entryBefore(cur.pos, *newest) {
		return true // never backwards
	}
	if s.reported.m == nil {
		s.reported.m = map[string]reportedMark{}
	}
	s.reported.tick++
	s.reported.m[key] = reportedMark{Entry{Created: newest.Created, FromNode: newest.FromNode, Seq: newest.Seq, Record: newest.Record, ID: newest.ID}, s.reported.tick}
	if len(s.reported.m) > MaxReportedMarks {
		oldest, at := "", uint64(0)
		for k, v := range s.reported.m {
			if oldest == "" || v.at < at {
				oldest, at = k, v.at
			}
		}
		delete(s.reported.m, oldest)
	}
	return true
}
