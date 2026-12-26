package node

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

type inboxWindow struct {
	limit     int
	filter    inboxFilter
	more      int
	moreToYou int // how many of more are for the agent itself
	nodes     map[string]bool
	page      *pageWindow
	look      *waitLook // of a waiting reader, or one that may wait
	cutoff    entryPosition
	full      bool

	open int // questions met that wait for the person

	// lapsed: the rooms where the look met posts whose time ended unread.
	lapsed []string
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

func (w *inboxWindow) merge(all, room []Entry) []Entry {
	if len(all) == 0 {
		return w.trim(room)
	}
	return w.trim(append(all, room...))
}

// takes says whether the entry is one for this window's page, and lets a
// waiting reader's look note it.
func (w *inboxWindow) takes(v *roomView, g *agentState, agent string, e Entry) (bool, error) {
	if w == nil || w.look == nil {
		return true, nil
	}
	if !w.filter.match(e) {
		return false, nil
	}
	return w.look.take(v, g, agent, e)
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
