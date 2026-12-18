package node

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
	maxUnindexedVersions = 8

	MaxReportedMarks = 2048

	MaxPendingMarks = MaxReportedMarks

	MaxSettleMarks = 64

	saltedPrefix = "settle:"

	NewestLineRunes = 64
)

var MaxReportedKeys = 2048

var MaxReportedTotal = 65536

type reportedMarks struct {
	mu      sync.Mutex
	m       map[string]*reportedSet
	pending map[string]pendingMark
	groups  map[string]map[chan struct{}]string
	tick    uint64
	ids     int
	limit   int
}

func (r *reportedMarks) keyCap() int {
	if r.limit > 0 {
		return r.limit
	}
	return MaxReportedMarks
}

func (s *Surface) marksOf(key string) *reportedMarks {
	if strings.HasPrefix(key, saltedPrefix) {
		return &s.settled
	}
	return &s.reported
}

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

type reportedSet struct {
	label, token string
	keys         map[string]int
	versions     map[reportedKV]int
	order        []reportedKV
	fp           string
	at           uint64
}

type pendingMark struct {
	label, key string
	gen        uint64
	set        *reportedSet
	at         uint64
}

type reportedKV struct{ k, v string }

func reportedKey(label, room string, f inboxFilter, salt string) string {
	var from []string
	for _, x := range f.from {
		from = append(from, x.label+"@"+x.node)
	}
	first := slices.Clone(f.first)
	notFirst := slices.Clone(f.notFirst)
	slices.Sort(from)
	slices.Sort(first)
	slices.Sort(notFirst)
	key := []any{label, room, slices.Compact(from), slices.Compact(first)}
	if len(notFirst) > 0 {
		key = append(key, slices.Compact(notFirst))
	}
	if salt != "" {
		key = append(key, salt)
	}
	b, _ := json.Marshal(key)
	if salt != "" {
		return saltedPrefix + string(b)
	}
	return string(b)
}

type waitItem struct {
	position entryPosition
	version  string
}

func reportedID(e *waitItem) reportedKV { return reportedKV{e.position.record, e.version} }

func fingerprint(es []waitItem) string {
	h := sha512.New384()

	buf := make([]byte, 0, 2*core.IDHexLen+2)
	for i := range es {
		e := &es[i]
		buf = append(buf[:0], e.position.record...)
		buf = append(buf, 0)
		buf = append(buf, e.version...)
		buf = append(buf, 1)
		h.Write(buf)
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

func (r *reportedMarks) current(key string) *reportedSet {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.m[key]
}

type waitReport struct {
	prior *reportedSet
	count int
	fp    string
}

func (r waitReport) disjoint(matches int, complete bool) bool {
	return complete && r.prior != nil && r.prior.fp == "" && matches == r.count
}

func (r *waitReport) batch(counted []waitItem) string {
	if r.fp == "" {
		r.fp = fingerprint(counted)
	}
	return r.fp
}

func (cur *reportedSet) lookup(id reportedKV, i int) int {
	if i < len(cur.order) && cur.order[i] == id {
		return i
	}
	return cur.find(id)
}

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

func (cur *reportedSet) report(counted []waitItem, candidates int) waitReport {
	r := waitReport{prior: cur, count: candidates}
	if cur != nil && cur.fp != "" && cur.fp == r.batch(counted) {
		r.count = 0
	}
	return r
}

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

	if n > MaxReportedKeys {
		next.fp = r.batch(counted)
	}
	return next
}

func (s *Surface) prepare(label, key string, counted []waitItem, r waitReport, complete bool) string {
	set := r.nextSet(counted, complete)
	var raw [8]byte
	rand.Read(raw[:])
	token := hex.EncodeToString(raw[:])
	marks := s.marksOf(key)
	marks.mu.Lock()
	defer marks.mu.Unlock()
	if marks.pending == nil {
		marks.pending = map[string]pendingMark{}
	}
	marks.tick++
	var gen uint64
	if r.prior != nil {
		gen = r.prior.at
	}
	for marks.pending[token].set != nil {
		rand.Read(raw[:])
		token = hex.EncodeToString(raw[:])
	}
	marks.ids += len(set.order)
	marks.pending[token] = pendingMark{label, key, gen, set, marks.tick}
	marks.trim(key)
	return token
}

func (s *Surface) CommitMark(agent, token string) (bool, error) {
	label, err := s.label(agent)
	if err != nil {
		return false, err
	}
	if token == "" {
		return false, nil
	}
	for _, marks := range []*reportedMarks{&s.reported, &s.settled} {
		if committed, found := marks.commit(label, token); found {
			return committed, nil
		}
	}
	return false, nil
}

func (r *reportedMarks) commit(label, token string) (committed, found bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.pending[token]
	if !ok {
		for _, cur := range r.m {
			if cur.token == token && cur.label == label {
				return true, true
			}
		}
		return false, false
	}
	if p.label != label {
		return false, true
	}
	delete(r.pending, token)
	now := r.m[p.key]
	if (now == nil && p.gen != 0) || (now != nil && now.at != p.gen) {
		r.ids -= len(p.set.order)
		return false, true
	}
	if now != nil {
		r.ids -= len(now.order)
	}
	if r.m == nil {
		r.m = map[string]*reportedSet{}
	}
	r.tick++
	p.set.at = r.tick
	p.set.label, p.set.token = label, token
	r.m[p.key] = p.set
	r.trim("")
	return true, true
}

func (s *Surface) RetireSettle(agent, salt string) error {
	label, err := s.label(agent)
	if err != nil {
		return err
	}
	if salt == "" {
		return nil
	}
	suffix := `"` + salt + `"]`
	r := &s.settled
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, set := range r.m {
		if set.label == label && strings.HasSuffix(k, suffix) {
			r.ids -= len(set.order)
			delete(r.m, k)
		}
	}
	for t, p := range r.pending {
		if p.label == label && strings.HasSuffix(p.key, suffix) {
			r.ids -= len(p.set.order)
			delete(r.pending, t)
		}
	}
	return nil
}

func (r *reportedMarks) trim(keep string) {
	for len(r.m) > r.keyCap() {
		r.dropOldest(true, false, "")
	}
	for len(r.pending) > r.keyCap() {
		r.dropOldest(false, true, "")
	}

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
	key     string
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

func waitPreview(n Entry) Entry {
	line, _, _ := strings.Cut(strings.TrimSpace(n.Text), "\n")
	n.Text = strings.Clone(capRunes(line, NewestLineRunes))
	n.TextCut = 0
	return n
}

func capRunes(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}
