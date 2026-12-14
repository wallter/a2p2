package node

// What `a2p2 wait` already reported (D118).
//
// Responsibility: let a re-armed wait ignore mail an earlier wait reported.
// Interface: InboxOpts.Mark, InboxView.Newest and Mark, Surface.CommitMark.
// Invariants: two phases. A look (inbox_mark) advances nothing: it returns the
// count, the newest message and a token that names, server-side, what it
// would add; the CLI commits the token (CommitMark) after it has printed, so
// a lost or late answer, or a CLI that died, reports the mail once more and
// never swallows it. The reported set (key and version) of each wait key is
// in memory only, so a daemon restart forgets it. No signed timestamp is
// used, so one member's clock cannot hide another room's mail. The set is
// bounded and drops its oldest ids first; when the matching mail passes the
// bound, a fingerprint of all of it is committed too, and the wait stays
// quiet while that set is unchanged. A wait marks nothing seen and keeps no
// receipt.
// Knobs: MaxReportedMarks (wait keys kept), MaxReportedKeys (messages kept
// per key), MaxPendingMarks (looks awaiting their commit).

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"sync"
)

const (
	// MaxReportedMarks is the most wait keys kept; the oldest advanced goes first.
	MaxReportedMarks = 1024
	// MaxPendingMarks is the most looks kept to be committed; the oldest goes first.
	MaxPendingMarks = 256
	// NewestLineRunes is the most characters of the newest message's text
	// that InboxView.Newest carries (its first line).
	NewestLineRunes = 64
)

// MaxReportedKeys is the most reported messages kept per wait key; the oldest
// is dropped first. A variable so that a test can lower it.
var MaxReportedKeys = 2048

// reportedMarks holds what each wait key reported and the looks awaiting a commit.
type reportedMarks struct {
	mu      sync.Mutex
	m       map[string]*reportedSet
	pending map[string]pendingMark
	tick    uint64
}

// reportedSet is immutable once stored.
type reportedSet struct {
	keys  map[string]struct{}
	order []string // oldest first
	fp    string   // fingerprint of the whole matching set when it passed the bound, else ""
	at    uint64
}

// pendingMark is what a look would add, kept until its commit.
type pendingMark struct {
	label, key string
	gen        uint64 // the committed set the look was made against (its at; 0 none)
	set        *reportedSet
	at         uint64
}

// reportedKV is a message key and version, for membership without building ids.
type reportedKV struct{ k, v string }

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

// fingerprint is a hash of the sorted ids of es.
func fingerprint(es []Entry) string {
	ids := make([]string, len(es))
	for i, e := range es {
		ids[i] = reportedID(e)
	}
	slices.Sort(ids)
	h := sha256.New()
	for _, id := range ids {
		h.Write([]byte(id))
		h.Write([]byte{1})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// freshOf is the part of counted (every message the look counts) that key has
// not reported: nothing while a bound-passing set is unchanged since its
// fingerprint was committed.
func (s *Surface) freshOf(key string, counted []Entry) (fresh []Entry, cur *reportedSet) {
	s.reported.mu.Lock()
	cur = s.reported.m[key]
	s.reported.mu.Unlock()
	if cur == nil {
		return counted, nil
	}
	if cur.fp != "" && len(counted) > MaxReportedKeys && fingerprint(counted) == cur.fp {
		return nil, cur
	}
	fresh = make([]Entry, 0, len(counted))
	for _, e := range counted {
		if _, ok := cur.keys[reportedID(e)]; !ok {
			fresh = append(fresh, e)
		}
	}
	return fresh, cur
}

// prepare keeps what a look reporting fresh would add to key's set (cur, may
// be nil) and returns the token that commits it. complete: the look reached
// every stream, so what it did not count is no longer unread; else nothing
// already reported is forgotten. Only the bounded newest suffix is turned
// into ids, in a slice of its own.
func (s *Surface) prepare(label, key string, cur *reportedSet, counted, fresh []Entry, complete bool) string {
	fresh = fresh[max(0, len(fresh)-MaxReportedKeys):]
	keep := MaxReportedKeys - len(fresh)
	var kept []string
	if cur != nil && keep > 0 {
		var still map[reportedKV]struct{}
		if complete {
			still = make(map[reportedKV]struct{}, len(counted))
			for _, e := range counted {
				still[reportedKV{e.Key, e.Version}] = struct{}{}
			}
		}
		for _, id := range cur.order {
			k, v, _ := strings.Cut(id, "\x00")
			if _, ok := still[reportedKV{k, v}]; !complete || ok {
				kept = append(kept, id)
			}
		}
		kept = kept[max(0, len(kept)-keep):]
	}
	order := make([]string, 0, len(kept)+len(fresh))
	order = append(order, kept...)
	for _, e := range fresh {
		order = append(order, reportedID(e))
	}
	keys := make(map[string]struct{}, len(order))
	for _, id := range order {
		keys[id] = struct{}{}
	}
	set := &reportedSet{keys: keys, order: order}
	if len(counted) > MaxReportedKeys {
		set.fp = fingerprint(counted)
	}
	var raw [8]byte
	rand.Read(raw[:])
	token := hex.EncodeToString(raw[:])
	s.reported.mu.Lock()
	defer s.reported.mu.Unlock()
	if s.reported.pending == nil {
		s.reported.pending = map[string]pendingMark{}
	}
	s.reported.tick++
	set.at = s.reported.tick
	var gen uint64
	if cur != nil {
		gen = cur.at
	}
	s.reported.pending[token] = pendingMark{label, key, gen, set, s.reported.tick}
	if len(s.reported.pending) > MaxPendingMarks {
		oldest, at := "", uint64(0)
		for t, p := range s.reported.pending {
			if oldest == "" || p.at < at {
				oldest, at = t, p.at
			}
		}
		delete(s.reported.pending, oldest)
	}
	return token
}

// CommitMark makes what the look named by token would add the reported set of
// its wait key, if agent is the one that looked. It is best effort: an
// unknown or evicted token, or one whose look was made before another
// commit of the same key, changes nothing, and that mail is reported once
// more.
func (s *Surface) CommitMark(agent, token string) error {
	label, err := s.label(agent)
	if err != nil {
		return err
	}
	s.reported.mu.Lock()
	defer s.reported.mu.Unlock()
	p, ok := s.reported.pending[token]
	if !ok || p.label != label {
		return nil
	}
	delete(s.reported.pending, token)
	if now := s.reported.m[p.key]; (now == nil && p.gen != 0) || (now != nil && now.at != p.gen) {
		return nil // another report was committed since this look: it is the older
	}
	if s.reported.m == nil {
		s.reported.m = map[string]*reportedSet{}
	}
	s.reported.m[p.key] = p.set
	if len(s.reported.m) > MaxReportedMarks {
		oldest, at := "", uint64(0)
		for k, v := range s.reported.m {
			if oldest == "" || v.at < at {
				oldest, at = k, v.at
			}
		}
		delete(s.reported.m, oldest)
	}
	return nil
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
