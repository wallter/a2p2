package node

// What `a2p2 wait` already reported (D118).
//
// Responsibility: let a re-armed wait ignore mail an earlier wait reported.
// Interface: InboxOpts.Mark, InboxView.Newest.
// Invariants: the set of reported messages (key and version) of each wait
// key is kept in memory only, so a daemon restart forgets it (the first wait
// afterwards may report old unread mail once). No signed timestamp is used,
// so one member's clock cannot hide another room's mail. A wait checks the
// set's generation and replaces the set in one locked step (advance): if
// another wait moved it during the look, the look is made again, so one
// message is reported by one wait. A wait marks nothing seen and keeps no
// receipt; a refused request changes nothing.
// A report that would overflow a set is refused, advancing nothing.
// Knobs: MaxReportedMarks (wait keys kept), MaxReportedKeys (messages kept per key).

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
)

const (
	// MaxReportedMarks is the most wait keys kept; the oldest advanced goes first.
	MaxReportedMarks = 1024
	// NewestLineRunes is the most characters of the newest message's text
	// that InboxView.Newest carries (its first line).
	NewestLineRunes = 64
)

// MaxReportedKeys is the most reported messages kept per wait key; a backlog
// of more unread messages than this is refused with a clear error. A variable
// so that a test can lower it.
var MaxReportedKeys = 2048

// reportedMarks maps a reportedKey to what that wait reported.
type reportedMarks struct {
	mu   sync.Mutex
	m    map[string]reportedSet
	tick uint64
}

// reportedSet is immutable once stored; advance replaces it.
type reportedSet struct {
	keys map[string]struct{}
	gen  uint64
	at   uint64
}

// reportedKey names one wait: the label, the room and the resolved filters
// as sets, so that equivalent filters share a set and a wait on one sender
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

func reportedID(e Entry) string { return e.Key + "\x00" + e.Version }

// reportedSnapshot is the set of key as it is now and its generation (0: none).
func (s *Surface) reportedSnapshot(key string) (uint64, map[string]struct{}) {
	s.reported.mu.Lock()
	defer s.reported.mu.Unlock()
	cur := s.reported.m[key]
	return cur.gen, cur.keys
}

// unreported is es without the messages in rep.
func unreported(es []Entry, rep map[string]struct{}) []Entry {
	if len(rep) == 0 {
		return es
	}
	out := make([]Entry, 0, len(es))
	for _, e := range es {
		if _, ok := rep[reportedID(e)]; !ok {
			out = append(out, e)
		}
	}
	return out
}

// advance makes the reported set of key what it held that is still unread
// (all, every message the look counted) plus fresh (what it reports now), if
// key is still at generation gen (complete: the look reached every stream,
// so what it did not count is no longer unread); false means another wait moved it and the
// look must be made again.
func (s *Surface) advance(key string, gen uint64, all, fresh []Entry, complete bool) (bool, error) {
	s.reported.mu.Lock()
	defer s.reported.mu.Unlock()
	cur := s.reported.m[key]
	if cur.gen != gen {
		return false, nil
	}
	keys := map[string]struct{}{}
	if complete {
		for _, e := range all {
			if _, ok := cur.keys[reportedID(e)]; ok {
				keys[reportedID(e)] = struct{}{}
			}
		}
	} else {
		// The look stopped short (a stream still fetching): what it did not
		// reach may be unread still, so nothing is forgotten.
		for k := range cur.keys {
			keys[k] = struct{}{}
		}
	}
	for _, e := range fresh {
		keys[reportedID(e)] = struct{}{}
	}
	if len(keys) > MaxReportedKeys {
		// Reporting would leave messages a wait cannot remember, and the next
		// wait would report them again, for ever: refuse, nothing changes.
		return false, codedErr(ErrorTooLarge, "%d unread messages match: more than a wait can track (%d); read them with your inbox tool, then wait again", len(keys), MaxReportedKeys)
	}
	if s.reported.m == nil {
		s.reported.m = map[string]reportedSet{}
	}
	s.reported.tick++
	s.reported.m[key] = reportedSet{keys, s.reported.tick, s.reported.tick} // a fresh generation from the cache-wide counter, even for a mark recreated after eviction
	if len(s.reported.m) > MaxReportedMarks {
		oldest, at := "", uint64(0)
		for k, v := range s.reported.m {
			if oldest == "" || v.at < at {
				oldest, at = k, v.at
			}
		}
		delete(s.reported.m, oldest)
	}
	return true, nil
}

// newestOf is the newest of es (oldest first) cut to what a report shows: the first line of its text.
func newestOf(es []Entry) Entry {
	n := es[len(es)-1]
	line, _, _ := strings.Cut(strings.TrimSpace(n.Text), "\n")
	if r := []rune(line); len(r) > NewestLineRunes {
		line = string(r[:NewestLineRunes])
	}
	n.Text = line
	n.TextCut = 0
	return n
}
