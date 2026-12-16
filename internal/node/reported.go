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
// bounded and drops its oldest ids first; when the proposed set passes the
// bound, a fingerprint of all of it is committed too, and the wait stays
// quiet while that set is unchanged. A wait marks nothing seen and keeps no
// receipt.
// Knobs: MaxReportedMarks (wait keys kept), MaxReportedKeys (messages kept
// per key), MaxReportedTotal (ids kept in all), MaxPendingMarks (looks awaiting their commit).

import (
	"cmp"
	"crypto/rand"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"iter"
	"slices"
	"strings"
	"sync"

	"github.com/wallter/a2p2/internal/core"
)

const (
	// Up to this many versions, scan the existing order instead of building a map.
	maxUnindexedVersions = 8

	// MaxReportedMarks is the most wait keys kept; the oldest advanced goes first.
	MaxReportedMarks = 2048
	// MaxPendingMarks is the most looks kept to be committed; the oldest goes first.
	MaxPendingMarks = MaxReportedMarks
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
	groups  map[string]map[chan struct{}]string // label -> grouped waits and their filter keys
	tick    uint64
	ids     int // sum of order lengths in m and pending, protected by mu
}

// watchConfirmations subscribes before the scan so a reader that catches
// up between the scan and the grouping pause cannot be missed. Coalesce
// confirmations: only a new inbox scan can decide whether to send a wake.
func (r *reportedMarks) watchConfirmations(label, key string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	r.mu.Lock()
	if r.groups == nil {
		r.groups = make(map[string]map[chan struct{}]string)
	}
	if r.groups[label] == nil {
		r.groups[label] = make(map[chan struct{}]string)
	}
	r.groups[label][ch] = key
	r.mu.Unlock()
	return ch, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.groups[label], ch)
		if len(r.groups[label]) == 0 {
			delete(r.groups, label)
		}
	}
}

// confirmed interrupts only a grouping pause whose previous report
// contains a version the reader just confirmed. Normal waits stay asleep.
func (r *reportedMarks) confirmed(label string, results []SeenResult) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for ch, key := range r.groups[label] {
		prior := r.m[key]
		if prior == nil || prior.fp != "" {
			continue
		}
		for _, res := range results {
			if !res.Confirmed || prior.find(reportedKV{res.Key, res.Version}) < 0 {
				continue
			}
			select {
			case ch <- struct{}{}:
			default:
			}
			break
		}
	}
}

// reportedSet is immutable once stored.
type reportedSet struct {
	label, token string             // identify a retry after a lost commit reply
	keys         map[string]int     // complete scan: one current version per message
	versions     map[reportedKV]int // incomplete scan: may retain older versions too
	order        []reportedKV       // oldest first
	fp           string             // fingerprint of the whole matching set when the proposed set overflowed
	at           uint64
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

// waitItem retains the fields needed for report ordering and deduplication.
// Only messages match a marked wait, so the position's record ID is
// also the key. An edit changes the version but keeps that position.
type waitItem struct {
	position entryPosition
	version  string
}

func reportedID(e *waitItem) reportedKV { return reportedKV{e.position.record, e.version} }

// fingerprint is a hash of the ids of es in the order the inbox lists them,
// which is deterministic, so no second list is built or sorted.
func fingerprint(es []waitItem) string {
	h := sha512.New384()
	// Reuse one buffer for the whole scan. Converting each string to
	// []byte for Write allocates twice per message on a large backlog.
	buf := make([]byte, 0, 2*core.IDHexLen+2)
	for i := range es {
		e := &es[i]
		buf = append(buf[:0], e.position.record...)
		buf = append(buf, 0)
		buf = append(buf, e.version...)
		buf = append(buf, 1)
		h.Write(buf)
	}
	return hex.EncodeToString(h.Sum(nil)[:16]) // 128-bit batch identifier, never a commit token
}

// current returns the immutable set for a wait. A different pointer
// means another wait committed or the set was evicted.
func (r *reportedMarks) current(key string) *reportedSet {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.m[key]
}

// The room walk selects the preview. A report only needs the number
// of new versions and the mark they were compared against.
type waitReport struct {
	prior *reportedSet
	count int
	fp    string
}

// disjoint requires a complete comparison. A restart, a fetching stream
// or a prior set capped at MaxReportedKeys leaves the overlap unknown.
func (r waitReport) disjoint(matches int, complete bool) bool {
	return complete && r.prior != nil && r.prior.fp == "" && matches == r.count
}

// batch shares one hash between a signal and overflow handling.
// Only nextSet decides whether the committed set needs it.
func (r *waitReport) batch(counted []waitItem) string {
	if r.fp == "" {
		r.fp = fingerprint(counted)
	}
	return r.fp
}

// A rearmed wait often sees the same messages in order. Fall back to
// the index when edits, arrivals or the scan order shift a position.
func (cur *reportedSet) lookup(id reportedKV, i int) int {
	if i < len(cur.order) && cur.order[i] == id {
		return i
	}
	return cur.find(id)
}

// find returns the position of this exact version, or -1 if it is new.
// Keep this fallback out of lookup so aligned scans inline the common path
// (BenchmarkWaitRearm).
//
//go:noinline
func (cur *reportedSet) find(id reportedKV) int {
	if cur.keys != nil {
		if pos, ok := cur.keys[id.k]; ok && cur.order[pos].v == id.v {
			return pos
		}
		return -1
	}
	if cur.versions != nil {
		if pos, ok := cur.versions[id]; ok {
			return pos
		}
		return -1
	}
	return slices.Index(cur.order, id)
}

// report reuses the walk's count. Only an overflow fingerprint can
// identify candidates already reported but evicted from the index.
func (cur *reportedSet) report(counted []waitItem, candidates int) waitReport {
	r := waitReport{prior: cur, count: candidates}
	if cur != nil && cur.fp != "" && cur.fp == r.batch(counted) {
		r.count = 0
	}
	return r
}

// nextSet keeps fresh ids first in priority, then previously reported
// ids in commit order. Walk backwards to stop at the bound, then restore
// oldest-first order for the next look. An incomplete scan cannot tell
// which previously reported messages are no longer unread.
func (r waitReport) nextSet(counted []waitItem, complete bool) *reportedSet {
	cur := r.prior
	n := len(counted)
	if !complete && cur != nil {
		n = r.count + len(cur.order)
	}
	order := make([]reportedKV, 0, min(n, MaxReportedKeys))
	for i := len(counted) - 1; i >= 0 && len(order) < min(r.count, MaxReportedKeys); i-- {
		id := reportedID(&counted[i])
		if cur != nil && r.count < len(counted) {
			if cur.lookup(id, i) >= 0 {
				continue
			}
		}
		order = append(order, id)
	}
	if cur != nil && len(order) < cap(order) {
		var still []bool
		// Each message occurs once. Only look up positions if some
		// previously reported messages disappeared from a complete scan.
		if complete && len(counted)-r.count < len(cur.order) {
			still = make([]bool, len(cur.order))
			offset := 0
			for i := range counted {
				if pos := cur.lookup(reportedID(&counted[i]), i+offset); pos >= 0 {
					if i == 0 {
						offset = pos
					}
					still[pos] = true
				}
			}
		}
		for i := len(cur.order) - 1; i >= 0 && len(order) < cap(order); i-- {
			if still == nil || still[i] {
				order = append(order, cur.order[i])
			}
		}
	}
	slices.Reverse(order)
	next := &reportedSet{order: order}
	if len(order) > maxUnindexedVersions {
		if complete {
			next.keys = make(map[string]int, len(order))
			for i, id := range order {
				next.keys[id.k] = i
			}
		} else {
			next.versions = make(map[reportedKV]int, len(order))
			for i, id := range order {
				next.versions[id] = i
			}
		}
	}
	// An interrupted scan can overflow by retaining old ids even if
	// the visible mail alone fits. Remember that exact view too, or a
	// re-armed watcher could report a visible id we just evicted.
	if n > MaxReportedKeys {
		next.fp = r.batch(counted)
	}
	return next
}

// prepare keeps the proposed set until the caller commits its token.
func (s *Surface) prepare(label, key string, counted []waitItem, r waitReport, complete bool) string {
	set := r.nextSet(counted, complete)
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
	if r.prior != nil {
		gen = r.prior.at
	}
	for s.reported.pending[token].set != nil {
		rand.Read(raw[:])
		token = hex.EncodeToString(raw[:])
	}
	s.reported.ids += len(set.order)
	s.reported.pending[token] = pendingMark{label, key, gen, set, s.reported.tick}
	s.reported.trim(key)
	return token
}

// CommitMark reports whether this token is the current mark for its wait.
// An expired, foreign or superseded token changes nothing. A retry after
// a lost reply succeeds without changing the age of the committed set.
func (s *Surface) CommitMark(agent, token string) (bool, error) {
	label, err := s.label(agent)
	if err != nil {
		return false, err
	}
	if token == "" {
		return false, nil
	}
	s.reported.mu.Lock()
	defer s.reported.mu.Unlock()
	p, ok := s.reported.pending[token]
	if !ok {
		// Only retries and unknown tokens need this bounded search.
		for _, cur := range s.reported.m {
			if cur.token == token && cur.label == label {
				return true, nil
			}
		}
		return false, nil
	}
	if p.label != label {
		return false, nil
	}
	delete(s.reported.pending, token)
	now := s.reported.m[p.key]
	if (now == nil && p.gen != 0) || (now != nil && now.at != p.gen) {
		s.reported.ids -= len(p.set.order)
		return false, nil
	}
	// Moving pending to committed keeps its IDs in the total. Only
	// the previous generation leaves the cache.
	if now != nil {
		s.reported.ids -= len(now.order)
	}
	if s.reported.m == nil {
		s.reported.m = map[string]*reportedSet{}
	}
	s.reported.tick++
	p.set.at = s.reported.tick
	p.set.label, p.set.token = label, token
	s.reported.m[p.key] = p.set
	s.reported.trim("")
	return true, nil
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
	// A few scans cost less than allocating and sorting the whole
	// cache (BenchmarkWaitMarkPressure). Bound the scans so a large
	// report cannot cause a full scan for every small set it displaces.
	for range 4 {
		if !r.overBudget() {
			return
		}
		r.dropOldest(true, true, keep)
	}
	if r.overBudget() {
		batch := make([]markVictim, 0, len(r.m)+len(r.pending))
		for v := range r.eligible(true, true, keep) {
			batch = append(batch, v)
		}
		slices.SortFunc(batch, func(a, b markVictim) int { return cmp.Compare(a.at, b.at) })
		for _, v := range batch {
			if !r.overBudget() {
				break
			}
			r.drop(v)
		}
	}
}

func (r *reportedMarks) overBudget() bool {
	return r.ids > MaxReportedTotal && len(r.m)+len(r.pending) > 1
}

type markVictim struct {
	key     string // token for pending reports
	at      uint64
	pending bool
}

func (r *reportedMarks) eligible(committed, pending bool, keep string) iter.Seq[markVictim] {
	return func(yield func(markVictim) bool) {
		if committed {
			for k, v := range r.m {
				if k != keep && !yield(markVictim{key: k, at: v.at}) {
					return
				}
			}
		}
		if pending {
			for t, p := range r.pending {
				if !yield(markVictim{key: t, at: p.at, pending: true}) {
					return
				}
			}
		}
	}
}

func (r *reportedMarks) dropOldest(committed, pending bool, keep string) {
	var oldest markVictim
	for v := range r.eligible(committed, pending, keep) {
		if oldest.key == "" || v.at < oldest.at {
			oldest = v
		}
	}
	if oldest.key != "" {
		r.drop(oldest)
	}
}

func (r *reportedMarks) drop(v markVictim) {
	if v.pending {
		r.ids -= len(r.pending[v.key].set.order)
		delete(r.pending, v.key)
	} else {
		r.ids -= len(r.m[v.key].order)
		delete(r.m, v.key)
	}
}

// waitPreview cuts the newest message to its first line.
func waitPreview(n Entry) Entry {
	line, _, _ := strings.Cut(strings.TrimSpace(n.Text), "\n")
	n.Text = strings.Clone(capRunes(line, NewestLineRunes))
	n.TextCut = 0
	return n
}
