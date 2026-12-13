package node

// A page of records for a request (PROTOCOL 4.4), and the room log it is drawn from.

import (
	"encoding/json"
	"slices"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

// ---- pages ----

// pageItem is one record of a page or an offer, with or without its text.
type pageItem struct {
	r    *rec
	text bool
}

func (it pageItem) wire() []byte {
	if it.text {
		return it.r.h.Record.Wire()
	}
	return it.r.h.Record.WithoutBody().Wire()
}

// buildPage is what this machine sends a peer whose detail is want, for
// the given authors (the model's page [R3]): text the peer wants first,
// then every record past the peer's position in each stream, predecessors
// and links first, stopping a stream at anything not sent, with text only
// where readable (the peer's permission as this machine sees it) says so.
// Records in skip were sent already and count as held by the peer;
// streams in blocked are left out. It returns at most limit records and
// maxBytes of wire objects, and whether it cut.
func (x *Exchange) buildPage(v *roomView, readable func(*rec) (bool, error), want map[string][]store.StreamDetail,
	authors []string, skip map[string]bool, blocked map[streamKey]bool, limit, maxBytes int) ([]pageItem, bool, error) {
	if err := v.ensure(); err != nil {
		return nil, false, err
	}
	reqC := func(k streamKey) int64 {
		for _, s := range want[k.author] {
			if s.E == k.epoch {
				return s.C
			}
		}
		return 0
	}
	var streams []streamKey
	for _, s := range v.streams {
		if k := (streamKey{s.Author, s.Epoch}); s.Contig > 0 && slices.Contains(authors, s.Author) && !blocked[k] {
			streams = append(streams, k)
		}
	}
	slices.SortFunc(streams, func(a, b streamKey) int {
		if a.author != b.author {
			return compareStr(a.author, b.author)
		}
		return compareStr(a.epoch, b.epoch)
	})
	withheld := func(id string) bool { return x.withhold != nil && x.withhold(id) }
	textOf := func(h *rec) (bool, error) {
		if h.reason != store.ReasonLive {
			return false, nil
		}
		if k := h.f.Kind; k != core.KindMessage && k != core.KindReplace {
			return true, nil
		}
		return readable(h)
	}
	// Every read of a stream here is bounded: atMost(k, n, upto) reads
	// positions n to upto of k, at most, and only when n is not read yet;
	// v.at would read the rest of the stream.
	atMost := func(k streamKey, n, upto int64) (*rec, error) {
		if n < 1 || n > v.contig[k] {
			return nil, nil
		}
		if h := v.byPos[k][n]; h != nil {
			return h, nil
		}
		if lo, ok := v.loaded[k]; ok && n >= lo {
			return nil, nil // read already, from lo on: not held
		}
		hs, err := v.rd.RecordsFromN(v.room, k.author, k.epoch, n, int(max(upto, n)-n+1))
		if err != nil {
			return nil, err
		}
		for _, h := range hs {
			v.keep(h)
		}
		return v.byPos[k][n], nil
	}
	var out []pageItem
	for _, k := range streams {
		for _, s := range want[k.author] {
			if s.E != k.epoch {
				continue
			}
			for _, n := range s.W {
				h, err := atMost(k, n, n)
				if err != nil {
					return nil, false, err
				}
				if h == nil || h.reason != store.ReasonLive || withheld(h.id) || skip[h.id] {
					continue
				}
				ok, err := readable(h)
				if err != nil {
					return nil, false, err
				}
				if ok {
					out = append(out, pageItem{h, true})
				}
			}
		}
	}
	// At most limit records of a stream can be in the page, so no more are
	// read: the first limit+1 of each stream that are not in skip (one
	// more, to tell that the page is cut) give the page and the cut the
	// whole stream would, since a record past them could only follow them
	// in the page. They are read limit+1 at a time, so a stream costs the
	// page's limit plus the records of it skip holds, which were sent
	// earlier in the exchange, never the rest of the stream.
	per := map[streamKey][]pageItem{}
	inPage := map[string]bool{}
	for _, k := range streams {
		from := reqC(k) + 1
		for n := from; n <= v.contig[k] && len(per[k]) <= limit; n++ {
			h, err := atMost(k, n, n+int64(limit))
			if err != nil {
				return nil, false, err
			}
			if h == nil || withheld(h.id) {
				break
			}
			if skip[h.id] {
				continue
			}
			text, err := textOf(h)
			if err != nil {
				return nil, false, err
			}
			per[k] = append(per[k], pageItem{h, text})
			inPage[h.id] = true
		}
	}
	// Within a stream by position; a stream's first record only after the
	// records it links to when they are in the page too. One whose link the
	// peer lacks and the page does not carry is left out.
	idx := map[streamKey]int{}
	emitted := map[string]bool{}
	for id := range skip {
		emitted[id] = true
	}
	for progress := true; progress; {
		progress = false
		for _, k := range streams {
			for idx[k] < len(per[k]) {
				it := per[k][idx[k]]
				ready := true
				for _, l := range it.r.f.Links {
					if !emitted[l.ID] && (inPage[l.ID] || l.Seq > reqC(streamKey{k.author, l.Epoch})) {
						ready = false
					}
				}
				if !ready {
					break
				}
				out = append(out, it)
				emitted[it.r.id] = true
				idx[k]++
				progress = true
			}
		}
	}
	size := 0
	for i, it := range out {
		if i == limit {
			return out[:i], true, nil
		}
		if size += len(it.wire()) + 1; size > maxBytes {
			return out[:i], true, nil
		}
	}
	return out, false, nil
}

func compareStr(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// readableBy says whether perm (a peer's permission as this machine sees
// it) lets the peer have a record's text: undecided is no.
func readableBy(v *roomView, perm members.Permission) func(*rec) (bool, error) {
	return func(h *rec) (bool, error) {
		a, err := textAccess(v, perm, h.author, h.f, h.id)
		return a == store.TextReadable, err
	}
}

// ---- the room log ----

// logHeads are rl's accepted entries no accepted entry names as parent,
// and its held and refused entries (PROTOCOL 4.1).
func (rl *roomLog) logHeads() (heads, extra []string) {
	parent := map[string]bool{}
	for id, row := range rl.state {
		if row.State == store.LogAccepted {
			for _, p := range rl.ents[id].Fields().Parents {
				parent[p] = true
			}
		}
	}
	for _, id := range sortedIDs(rl.state) {
		switch rl.state[id].State {
		case store.LogAccepted:
			if !parent[id] {
				heads = append(heads, id)
			}
		case store.LogHeld, store.LogRefused:
			extra = append(extra, id)
		}
	}
	if len(heads) > MaxLogHeads {
		heads = heads[:MaxLogHeads]
	}
	if len(extra) > maxLogExtra {
		extra = extra[:maxLogExtra]
	}
	return heads, extra
}

// entriesFor returns, as rl passes them on (accepted in causal order, then
// held and refused as evidence), the entries not at or before heads and
// not in extra, at most MaxLogEntries and maxBytes of wire objects, and
// whether more were left out. With known false (nothing is known of the
// peer's log) every entry goes. Evidence goes only if evidence says so
// (nil: all of it); unlisted says whether the peer could hold it without
// listing it (its extra is full, or its log is not known), and the ids of
// such evidence sent are returned, for the caller to send once.
func (rl *roomLog) entriesFor(heads, extra []string, known bool, maxBytes int,
	evidence func(id string, unlisted bool) bool) (out []json.RawMessage, more bool, unlisted []string) {
	have := map[string]bool{}
	full := !known || len(extra) >= maxLogExtra
	var top string // the highest id the peer listed
	if known {
		todo := slices.Clone(heads)
		for len(todo) > 0 {
			id := todo[len(todo)-1]
			todo = todo[:len(todo)-1]
			v := rl.ents[id]
			if have[id] || v == nil {
				continue
			}
			have[id] = true
			todo = append(todo, v.Fields().Parents...)
		}
		for _, id := range extra {
			have[id] = true
			top = max(top, id)
		}
	}
	size := 0
	for _, v := range rl.mach.Offer() {
		id := v.ID()
		if have[id] {
			continue
		}
		ev := rl.state[id].State != store.LogAccepted
		un := ev && full && (!known || id > top)
		if ev && evidence != nil && !evidence(id, un) {
			continue
		}
		w := v.Wire()
		if size += len(w) + 1; len(out) == MaxLogEntries || size > maxBytes {
			return out, true, unlisted
		}
		out = append(out, json.RawMessage(w))
		if un {
			unlisted = append(unlisted, id)
		}
	}
	return out, false, unlisted
}

// acceptedOnly is an evidence filter that sends none.
func acceptedOnly(string, bool) bool { return false }

func rawBytes(xs []json.RawMessage) [][]byte {
	out := make([][]byte, len(xs))
	for i, x := range xs {
		out[i] = x
	}
	return out
}
