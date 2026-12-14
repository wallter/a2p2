package node

// The mark of `a2p2 wait` (D118): the newest message a wait already reported.
//
// Responsibility: let a re-armed wait ignore mail an earlier wait reported.
// Interface: InboxOpts.Mark, InboxView.Newest.
// Invariants: in memory only, so a daemon restart forgets it (the first
// wait afterwards may report old unread mail once); it marks nothing seen.
// Knobs: none.

import (
	"strings"
	"sync"
)

// reportedMarks maps a reportedKey to the position of the newest message reported.
type reportedMarks struct {
	mu sync.Mutex
	m  map[string]Entry
}

// reportedKey names one wait: the label, the room and the filters, so that
// a wait on one sender does not hide another's mail from a wait on all.
func reportedKey(label, room string, o InboxOpts) string {
	return strings.Join([]string{label, room, strings.Join(o.From, "\x01"), strings.Join(normalFirst(o.First), "\x01")}, "\x00")
}

// withReported narrows f to messages after the mark of key (the later of it and f's own after).
func (s *Surface) withReported(f inboxFilter, key string) inboxFilter {
	f.only = true
	s.reported.mu.Lock()
	defer s.reported.mu.Unlock()
	if a, ok := s.reported.m[key]; ok && (f.after == nil || entryBefore(*f.after, a)) {
		f.after = &a
	}
	return f
}

// report moves the mark of key to the newest entry of v and names it in v.Newest.
func (s *Surface) report(key string, v *InboxView) {
	if len(v.Entries) == 0 {
		return
	}
	last := v.Entries[len(v.Entries)-1]
	v.Newest = &last
	pos := Entry{Created: last.Created, FromNode: last.FromNode, Seq: last.Seq, Record: last.Record, ID: last.ID}
	s.reported.mu.Lock()
	defer s.reported.mu.Unlock()
	if s.reported.m == nil {
		s.reported.m = map[string]Entry{}
	}
	s.reported.m[key] = pos
}
