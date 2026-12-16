package node

import (
	"slices"
	"sort"
)

// A room's (limit+1)th matching entry cannot make the combined page.
// Keep the oldest matches as we walk, counting everything left out. A
// nil window keeps the entire listing (questions and thread watches).
type inboxWindow struct {
	limit  int
	filter inboxFilter
	more   int
	nodes  map[string]bool
	page   *pageWindow
	cutoff entryPosition
	full   bool

	// A marked wait returns only the newest fresh message. Keep the
	// immutable prior set for both preview selection and the commit.
	prior       *reportedSet
	priorOffset int
	counted     []waitItem
	candidates  int
}

// A console window keeps all questions and replies separate from the
// bounded page. Ordinary entries in other rooms only affect the counts.
type pageWindow struct {
	room      string
	forPerson func(Entry) bool
	counts    map[string]int
	questions []Entry
}

func (w *inboxWindow) questions() []Entry {
	if w == nil || w.page == nil {
		return nil
	}
	return w.page.questions
}

func newInboxWindow(f inboxFilter, limit int) *inboxWindow {
	return &inboxWindow{limit: limit, filter: f, nodes: make(map[string]bool)}
}

func (w *inboxWindow) add(es []Entry, e Entry) []Entry {
	if w == nil {
		return append(es, e)
	}
	e.addNodes(w.nodes)
	if p := w.page; p != nil {
		if p.forPerson(e) {
			p.questions = append(p.questions, e)
			return es
		}
		p.counts[e.Room]++
		if e.Room != p.room {
			return es
		}
	}
	if !w.filter.match(e) {
		return es
	}
	if w.filter.mark {
		if !w.track(waitItem{e.position(), e.Version}) {
			return es
		}
		return keepNewest(es, e)
	}
	// Once any room or merged page has limit entries, a later item
	// cannot displace them. Earlier items still compete across rooms.
	if !w.full && len(es) == w.limit {
		w.order(es)
	}
	if w.full && !e.position().before(w.cutoff) {
		w.more++
		return es
	}
	// Sort in batches to bound scratch space even for out-of-order streams.
	es = append(es, e)
	if len(es) >= 2*w.limit {
		return w.trim(es)
	}
	return es
}

// track records a match for the next mark and reports whether it is
// a candidate for a fresh wake. Both forms of wait share this set.
func (w *inboxWindow) track(item waitItem) bool {
	var known bool
	if prior := w.prior; prior != nil {
		n := len(w.counted)
		pos := prior.lookup(reportedID(&item), n+w.priorOffset)
		known = pos >= 0
		// A reader often drains a prefix. Align subsequent guesses with
		// the first match. lookup still checks both ID and version.
		if n == 0 && known {
			w.priorOffset = pos
		}
		// Readers often drain the oldest mail first. Reserve the remaining
		// suffix plus one arrival, even after overflow. If the first match
		// is unknown after overflow, it may be an evicted ID. Reserve the
		// prior size then, or when a different scan order fills the slice.
		if n == cap(w.counted) && (known || prior.fp != "" || n >= DefaultInboxLimit) {
			size := len(prior.order) + 1
			if n == 0 && known {
				size -= pos
			}
			w.counted = slices.Grow(w.counted, max(0, size-n))
		}
	}
	w.counted = append(w.counted, item)
	if !known {
		w.candidates++
	}
	return !known
}

// keepNewest needs at most one entry, including when merging rooms.
func keepNewest(es []Entry, e Entry) []Entry {
	if len(es) == 0 {
		return append(es, e)
	}
	if entryBefore(es[0], e) {
		es[0] = e
	}
	return es
}

func (w *inboxWindow) merge(all, room []Entry) []Entry {
	if w != nil && w.filter.mark && len(room) > 0 {
		return keepNewest(all, room[0])
	}
	if len(all) == 0 {
		return w.trim(room)
	}
	return w.trim(append(all, room...))
}

func (w *inboxWindow) report() waitReport {
	// add already checked each version against this immutable mark.
	// With no candidate there is nothing to order or commit. Keep the
	// prior pointer so a concurrent eviction still invalidates the wait.
	if w.candidates == 0 {
		return waitReport{prior: w.prior}
	}
	// A candidate can still be a repeat when the prior set overflowed.
	// Compare that fingerprint in inbox order, independent of scan order.
	// A marked scan lists each message once. The final tie-breaker is
	// its unique record ID, so equal positions need no stable ordering.
	if len(w.counted) > 1 {
		sort.Slice(w.counted, func(i, j int) bool {
			return w.counted[i].position.before(w.counted[j].position)
		})
	}
	return w.prior.report(w.counted, w.candidates)
}

func (w *inboxWindow) order(es []Entry) {
	sortEntries(es)
	last := es[w.limit-1].position()
	if !w.full || last.before(w.cutoff) {
		w.cutoff, w.full = last, true
	}
}

func (w *inboxWindow) trim(es []Entry) []Entry {
	if w == nil || len(es) <= w.limit {
		return es
	}
	w.order(es)
	w.more += len(es) - w.limit
	clear(es[w.limit:])
	return es[:w.limit]
}
