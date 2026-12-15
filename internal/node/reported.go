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
// per key), MaxReportedTotal (ids kept in all), MaxPendingMarks (looks awaiting their commit).

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"hash/fnv"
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

// MaxReportedTotal is the most ids kept in the committed and the pending sets
// together; the oldest sets are evicted first.
var MaxReportedTotal = 65536

// reportedMarks holds what each wait key reported and the looks awaiting a commit.
type reportedMarks struct {
	mu      sync.Mutex
	m       map[string]*reportedSet
	pending map[string]pendingMark
	tick    uint64
}

// reportedSet is immutable once stored.
type reportedSet struct {
	keys  map[reportedKV]struct{}
	order []reportedKV // oldest first
	fp    string       // fingerprint of the whole matching set when it passed the bound, else ""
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

func reportedID(e Entry) reportedKV { return reportedKV{e.Key, e.Version} }

// fingerprint is a hash of the ids of es in the order the inbox lists them,
// which is deterministic, so no second list is built or sorted.
func fingerprint(es []Entry) string {
	h := fnv.New128a() // not security: it only notices that the set changed
	for _, e := range es {
		h.Write([]byte(e.Key))
		h.Write([]byte{0})
		h.Write([]byte(e.Version))
		h.Write([]byte{1})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// current returns the immutable set for a wait. A different pointer
// means another wait committed or the set was evicted.
func (r *reportedMarks) current(key string) *reportedSet {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.m[key]
}

// freshOf is the part of counted (every message the look counts) that key has
// not reported: nothing while a bound-passing set is unchanged since its
// fingerprint was committed.
func (s *Surface) freshOf(key string, counted []Entry) (fresh []Entry, cur *reportedSet) {
	cur = s.reported.current(key)
	if cur == nil {
		return counted, nil
	}
	if cur.fp != "" && len(counted) > MaxReportedKeys && fingerprint(counted) == cur.fp {
		return nil, cur
	}
	for i := range counted {
		if _, ok := cur.keys[reportedID(counted[i])]; !ok {
			if fresh == nil {
				fresh = make([]Entry, 0, len(counted)-i)
			}
			fresh = append(fresh, counted[i])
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
	var kept []reportedKV
	if cur != nil && keep > 0 {
		var still map[reportedKV]struct{}
		if complete {
			still = make(map[reportedKV]struct{}, len(counted))
			for _, e := range counted {
				still[reportedID(e)] = struct{}{}
			}
		}
		for _, id := range cur.order {
			if _, ok := still[id]; !complete || ok {
				kept = append(kept, id)
			}
		}
		kept = kept[max(0, len(kept)-keep):]
	}
	order := make([]reportedKV, 0, len(kept)+len(fresh))
	order = append(order, kept...)
	for _, e := range fresh {
		order = append(order, reportedID(e))
	}
	keys := make(map[reportedKV]struct{}, len(order))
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
	var gen uint64
	if cur != nil {
		gen = cur.at
	}
	s.reported.pending[token] = pendingMark{label, key, gen, set, s.reported.tick}
	s.reported.trim(key)
	return token
}

// CommitMark makes what the look named by token would add the reported set of
// its wait key, if agent is the one that looked. It is best effort: an
// unknown or evicted token, or one whose look was made before another
// commit of the same key, changes nothing, and that mail is reported once
// more. The set's age is that of the commit, so it cannot evict itself.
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
	s.reported.tick++
	p.set.at = s.reported.tick
	s.reported.m[p.key] = p.set
	s.reported.trim("")
	return nil
}

// trim keeps the caches within their bounds, oldest first: MaxReportedMarks
// committed sets, MaxPendingMarks pending looks, and MaxReportedTotal ids in
// both together. The committed set of keep, which a pending look was
// prepared against, is never evicted by that look. The caller holds mu.
func (r *reportedMarks) trim(keep string) {
	for len(r.m) > MaxReportedMarks {
		r.dropOldest(true, false, "")
	}
	for len(r.pending) > MaxPendingMarks {
		r.dropOldest(false, true, "")
	}
	total := 0
	for _, v := range r.m {
		total += len(v.order)
	}
	for _, p := range r.pending {
		total += len(p.set.order)
	}
	for total > MaxReportedTotal && len(r.m)+len(r.pending) > 1 {
		n := r.dropOldest(true, true, keep)
		if n == 0 {
			break
		}
		total -= n
	}
}

// dropOldest removes the oldest committed set and/or pending look and says
// how many ids that held.
func (r *reportedMarks) dropOldest(committed, pending bool, keep string) int {
	var ok string
	var oat uint64
	isPending := false
	if committed {
		for k, v := range r.m {
			if k != keep && (ok == "" || v.at < oat) {
				ok, oat = k, v.at
			}
		}
	}
	if pending {
		for t, p := range r.pending {
			if ok == "" || p.at < oat {
				ok, oat, isPending = t, p.at, true
			}
		}
	}
	if ok == "" {
		return 0
	}
	if isPending {
		n := len(r.pending[ok].set.order)
		delete(r.pending, ok)
		return n
	}
	n := len(r.m[ok].order)
	delete(r.m, ok)
	return n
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
