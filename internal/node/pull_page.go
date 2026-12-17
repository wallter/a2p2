package node

import (
	"encoding/json"
	"slices"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

type pageItem struct {
	r    *rec
	text bool
}

func (it pageItem) wire() []byte {
	if it.text {
		return it.r.wire.Wire()
	}
	return it.r.wire.WithoutBody().Wire()
}

func (x *Exchange) buildPage(v *roomView, readable func(*rec) (bool, error), want map[string][]store.StreamDetail,
	authors []string, skip map[string]bool, blocked map[streamKey]bool, limit, maxBytes int) ([]pageItem, bool, error) {
	if err := v.ensure(); err != nil {
		return nil, false, err
	}
	reqC := func(k streamKey) int64 { return detailC(want[k.author], k.epoch) }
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
	var out []pageItem
	for _, k := range streams {
		for _, s := range want[k.author] {
			if s.E != k.epoch {
				continue
			}
			for _, n := range s.W {
				h, err := v.at(k, n, 1)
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

	per := map[streamKey][]pageItem{}
	inPage := map[string]bool{}
	for _, k := range streams {
		from := reqC(k) + 1
		for n := from; n <= v.contig[k] && len(per[k]) <= limit; n++ {
			h, err := v.at(k, n, limit+1)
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

	idx := map[streamKey]int{}
	emitted := map[string]bool{}
	for id, held := range skip {
		emitted[id] = held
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

func readableBy(v *roomView, perm members.Permission) func(*rec) (bool, error) {
	return func(h *rec) (bool, error) {
		a, err := textAccess(v, perm, h.author, h.f, h.id)
		return a == store.TextReadable, err
	}
}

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

func (rl *roomLog) entriesFor(heads, extra []string, known bool, maxBytes int,
	evidence func(id string, unlisted bool) bool) (out []json.RawMessage, more bool, unlisted []string) {
	have := map[string]bool{}
	full := !known || len(extra) >= maxLogExtra
	var top string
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

func acceptedOnly(string, bool) bool { return false }

func rawBytes(xs []json.RawMessage) [][]byte {
	out := make([][]byte, len(xs))
	for i, x := range xs {
		out[i] = x
	}
	return out
}
