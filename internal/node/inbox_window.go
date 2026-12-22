package node

import (
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type inboxWindow struct {
	limit  int
	filter inboxFilter
	more   int
	// moreToYou and toYou: how many of more, and of a marked wait's
	// candidates, are for the agent itself.
	moreToYou, toYou int
	nodes            map[string]bool
	page             *pageWindow
	cutoff           entryPosition
	full             bool

	prior       *reportedSet
	priorOffset int
	counted     []waitItem
	candidates  int
	oldest      time.Time
	// lapsed, unless nil: the room-wide posts whose time ended unread, by room.
	lapsed   map[string][]string
	unlisted []string // versions among the candidates whose file list is still to come
}

func isMentionIdent(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '@'
}

func mentionsHuman(text string) bool {
	const needle = "@human"
	lower := strings.ToLower(text)
	for off := 0; off < len(lower); {
		i := strings.Index(lower[off:], needle)
		if i < 0 {
			return false
		}
		start := off + i
		end := start + len(needle)
		off = start + 1
		if start > 0 {
			prev, _ := utf8.DecodeLastRuneInString(lower[:start])
			if isMentionIdent(prev) || prev == '.' {
				continue
			}
		}
		if end < len(lower) {
			next, size := utf8.DecodeRuneInString(lower[end:])
			if isMentionIdent(next) {
				continue
			}
			if next == '.' && end+size < len(lower) {
				after, _ := utf8.DecodeRuneInString(lower[end+size:])
				if isMentionIdent(after) {
					continue
				}
			}
		}
		return true
	}
	return false
}

type pageWindow struct {
	self      string
	mentions  map[string]int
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
		// Count textual mentions across rooms without changing receipt semantics.
		if (e.Kind == EntryMessage || e.Kind == EntryReplaced) && strings.Contains(e.Text, "@") &&
			!(e.FromNode == p.self && fromLabel(e) == HumanLabel) && mentionsHuman(e.Text) {
			if p.mentions == nil {
				p.mentions = make(map[string]int)
			}
			p.mentions[e.Room]++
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
		if e.ToYou {
			w.toYou++
		}
		if !e.Created.IsZero() && (w.oldest.IsZero() || e.Created.Before(w.oldest)) {
			w.oldest = e.Created
		}
		return keepNewest(es, e)
	}

	if !w.full && len(es) == w.limit {
		w.order(es)
	}
	if w.full && !e.position().before(w.cutoff) {
		w.more++
		if e.ToYou {
			w.moreToYou++
		}
		return es
	}

	es = append(es, e)
	if len(es) >= 2*w.limit {
		return w.trim(es)
	}
	return es
}

func (w *inboxWindow) track(item waitItem) bool {
	var known bool
	if prior := w.prior; prior != nil {
		n := len(w.counted)
		pos := prior.lookup(reportedID(&item), n+w.priorOffset)
		known = pos >= 0

		if n == 0 && known {
			w.priorOffset = pos
		}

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

// noteList records a version that just became a candidate of a marked wait
// and has no file list yet. The page's details cover only its newest message.
func (w *inboxWindow) noteList(v *roomView, ver *rec) {
	if _, pending := v.listState(ver); pending {
		w.unlisted = append(w.unlisted, ver.id)
	}
}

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

	if w.candidates == 0 {
		return waitReport{prior: w.prior}
	}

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
	w.moreToYou += countToYou(es[w.limit:])
	clear(es[w.limit:])
	return es[:w.limit]
}
