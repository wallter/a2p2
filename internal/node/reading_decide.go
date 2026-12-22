package node

import (
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

type inboxItem struct {
	h, text, ver *rec
	kind, key    string
}

func (i inboxItem) read() store.Read {
	r := store.Read{Key: i.key, Msg: i.h.id}
	if i.h.f.Kind != core.KindMessage {
		r.Msg = i.h.f.Ref
	}
	if i.ver != nil {
		r.Version = i.ver.id
	}
	return r
}

func (v *roomView) decide(g *agentState, agent string, h *rec) (inboxItem, *rec, error) {
	i := inboxItem{h: h, key: h.id}
	switch h.f.Kind {
	case core.KindMessage:
		if !relevant(h, v.self, agent) || !g.inTime(h, v.self) || g.keptOut(h) {
			return inboxItem{}, nil, nil
		}
		if ok, err := v.unconfirmed(g, agent, h); err != nil || !ok {
			return inboxItem{}, nil, err
		}
		if v.lapsed(agent, h) {
			g.noteLapsed(h)
			return inboxItem{}, nil, nil
		}
		return v.messageItem(h)
	case core.KindWithdraw:
		if h.effect != store.EffectOK {
			return inboxItem{}, nil, nil
		}
		saw, _, err := v.seenVersion(g, h.f.Ref)
		if err == nil && !saw {
			var shown string
			shown, err = v.shownVersion(g, h.f.Ref)
			saw = shown != ""
		}
		if err != nil || !saw {
			return inboxItem{}, nil, err
		}
		if tells, err := v.tellsWithdrawal(g, h); err != nil || !tells {
			return inboxItem{}, nil, err
		}
		i.kind = EntryWithdrawn
	case core.KindReplace:
		if h.effect != store.EffectOK {
			return inboxItem{}, nil, nil
		}
		saw, vr, err := v.seenVersion(g, h.f.Ref)
		if err != nil {
			return inboxItem{}, nil, err
		}
		t, err := v.get(h.f.Ref)
		if err != nil || t == nil || t.reason == store.ReasonWithdrawn {
			return inboxItem{}, nil, err
		}
		behind := t.f.Seq <= g.cursor[t.stream()]   // if the clock was set back since it lapsed
		if !saw && (behind || v.lapsed(agent, t)) { // else the inbox still has the message, as edited
			shown, err := v.shownVersion(g, t.id)
			if err != nil {
				return inboxItem{}, nil, err
			}
			if vr, err = v.get(shown); err != nil {
				return inboxItem{}, nil, err
			}
			saw = shown != ""
		}
		if !saw {
			return inboxItem{}, nil, nil
		}
		if vr != nil && !newer(h, vr) {
			return inboxItem{}, nil, nil
		}
		rs, err := v.counted(h.f.Ref, core.KindReplace)
		if err != nil {
			return inboxItem{}, nil, err
		}
		for _, o := range rs {
			if o.reason != store.ReasonWithdrawn && newer(o, h) {
				return inboxItem{}, nil, nil
			}
		}
		switch h.reason {
		case store.ReasonMissing:
			return inboxItem{}, h, nil
		case store.ReasonLive:
		default:
			return inboxItem{}, nil, nil
		}
		i.kind, i.text, i.ver = EntryReplaced, h, h
	default:
		return inboxItem{}, nil, nil
	}
	if seen, err := g.confirmed(i.key); err != nil || seen {
		return inboxItem{}, nil, err
	}
	return i, nil, nil
}

// messageItem is a message as an inbox shows it, or the record it waits for.
func (v *roomView) messageItem(h *rec) (inboxItem, *rec, error) {
	expired := inboxItem{h: h, kind: EntryExpired, key: expiredMark + h.id}
	switch h.reason {
	case store.ReasonWithdrawn, store.ReasonNotAdmitted:
		return inboxItem{}, nil, nil
	case store.ReasonMissing:
		return inboxItem{}, h, nil
	case store.ReasonExpired:
		return expired, nil, nil
	}
	text, ver, wait, err := v.currentText(h)
	if err != nil || wait != nil {
		return inboxItem{}, wait, err
	}
	if ver.reason != store.ReasonLive {
		return expired, nil, nil
	}
	return inboxItem{h: h, text: text, ver: ver, kind: EntryMessage, key: h.id}, nil, nil
}

func (v *roomView) addHead(heads map[string][]string, r *rec) (bool, error) {
	var keep []string
	for _, id := range heads[r.author] {
		h, err := v.get(id)
		if err != nil {
			return false, err
		}
		if h == nil || v.descends(r, h) {
			continue
		}
		if h.id == r.id || v.descends(h, r) {
			return true, nil
		}
		keep = append(keep, id)
	}
	heads[r.author] = append(keep, r.id)
	return len(keep) != 0, nil
}

func (v *roomView) listing(g *agentState, agent string, w *inboxWindow) ([]Entry, []Wait, error) {

	if w != nil && w.filter.signalOnly {
		if w.filter.wake && g.receipts == nil {
			var err error
			if g.receipts, err = v.rd.Receipts(agent, v.room); err != nil {
				return nil, nil, err
			}
		}
		_, ws, err := v.walk(g, agent, func(i inboxItem) error {

			h := i.h
			if w.filter.wake && (!admits(store.LevelAddressed, h) || i.ver != nil && g.receipts[i.key] == i.ver.id) {
				return nil
			}
			if i.kind == EntryMessage && w.filter.matchesMessage(h.f.Agent, h.author, i.text.f.Text) {
				if w.track(waitItem{h.position(), i.ver.id}) {
					w.noteList(v, i.ver)
				}
			}
			return nil
		})
		return nil, ws, err
	}

	var heads map[string][]string
	firstQuestion := len(w.questions())
	var entries []Entry
	_, ws, err := v.walk(g, agent, func(i inboxItem) error {
		e, err := v.header(i)
		if err != nil {
			return err
		}
		e.ToYou = e.addressedTo(v.self, agent)
		e.OnlyYou = e.ToYou && len(e.To) == 1 && e.Text != ""
		if i.kind != EntryVoided {
			if heads == nil {
				heads, err = v.rd.ReadHeads(agent, v.room)
				if err != nil {
					return err
				}
			}
			e.Late, err = v.addHead(heads, i.h)
			if err != nil {
				return err
			}
		}
		if w == nil {
			entries = append(entries, e)
			return nil
		}
		before := w.candidates
		entries = w.add(entries, e)
		if w.candidates > before {
			w.noteList(v, i.ver)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if w != nil && g.lapsed > 0 {
		w.lapsed = append(w.lapsed, v.room)
	}
	entries = w.trim(entries)

	for _, batch := range [][]Entry{entries, w.questions()[firstQuestion:]} {
		for i := range batch {
			if err := v.details(&batch[i]); err != nil {
				return nil, nil, err
			}
		}
	}
	return entries, ws, nil
}

func (v *roomView) walk(g *agentState, agent string, visit func(inboxItem) error) (map[streamKey]int64, []Wait, error) {
	pos := copyCursor(g.cursor)
	g.withdrawn = map[string]string{}
	wait := map[streamKey]Wait{}
	for progress := true; progress; {
		progress = false
		for _, s := range v.streams {
			k := streamKey{s.Author, s.Epoch}
			if u, err := v.unseeded(g, k); err != nil {
				return nil, nil, err
			} else if u {
				continue
			}
			for {
				n := v.nextCandidate(k, pos[k]+1, agent)
				if n-1 > pos[k] {
					pos[k] = n - 1
					progress = true
				}
				cold := v.byPos[k][n] == nil
				h, err := v.readAt(k, n)
				if err != nil {
					return nil, nil, err
				}
				if h == nil {
					break
				}
				linked := true
				for _, l := range h.f.Links {
					if pos[streamKey{h.author, l.Epoch}] < l.Seq {
						linked = false
					}
				}
				if !linked {
					wait[k] = Wait{Room: v.room, Author: k.author, Epoch: k.epoch, Have: s.Contig, Known: s.Contig, Reason: WaitLink}
					break
				}
				if cold && visit != nil {
					if err := v.primeUnread(g, k, n); err != nil {
						return nil, nil, err
					}
				}
				item, block, err := v.decide(g, agent, h)
				if err != nil {
					return nil, nil, err
				}
				if block != nil {
					wait[k] = Wait{Room: v.room, Author: k.author, Epoch: k.epoch, Have: s.Contig, Known: s.Contig,
						Reason: WaitText, At: block.id}
					break
				}
				delete(wait, k)
				if item.h != nil {
					if visit == nil {
						break
					}
					if err := visit(item); err != nil {
						return nil, nil, err
					}
				}
				pos[k] = n
				progress = true
			}
		}
	}
	if visit != nil {
		if err := v.voided(g, visit); err != nil {
			return nil, nil, err
		}
	}
	var ws []Wait
	for _, s := range v.streams {
		if s.Known > s.Contig {
			ws = append(ws, Wait{Room: v.room, Author: s.Author, Epoch: s.Epoch, Have: s.Contig, Known: s.Known,
				Since: s.KnownAt, Reason: WaitGap})
		}
		if w, ok := wait[streamKey{s.Author, s.Epoch}]; ok {
			ws = append(ws, w)
		}
	}
	return pos, ws, nil
}

func (v *roomView) voided(g *agentState, visit func(inboxItem) error) error {
	if !v.hiddenAuthors {
		return nil
	}
	rs, err := v.rd.Reads(g.agent, v.room)
	if err != nil {
		return err
	}

	done := map[string]bool{}
	for _, r := range rs {
		if r.Version == "" || done[r.Msg] {
			continue
		}
		done[r.Msg] = true
		h, ok, err := v.rd.Record(v.room, r.Msg)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		x := v.keep(h)
		if !v.hidden(x.author) {
			continue
		}
		key := voidedMark + x.id
		if seen, err := g.confirmed(key); err != nil || seen {
			if err != nil {
				return err
			}
			continue
		}
		if err := visit(inboxItem{h: x, kind: EntryVoided, key: key}); err != nil {
			return err
		}
	}
	return nil
}

func (v *roomView) threadEntry(h *rec) (*Entry, error) {
	item, err := v.threadItem(h)
	if err != nil || item.h == nil {
		return nil, err
	}
	return v.render(item)
}

func (v *roomView) threadItem(h *rec) (inboxItem, error) {
	switch h.reason {
	case store.ReasonExpired:
		return inboxItem{h: h, kind: EntryExpired, key: expiredMark + h.id}, nil
	case store.ReasonLive:
		text, ver, wait, err := v.currentText(h)
		if err != nil || wait != nil {
			return inboxItem{}, err
		}
		if ver.reason != store.ReasonLive {
			return inboxItem{h: h, kind: EntryExpired, key: expiredMark + h.id}, nil
		}
		return inboxItem{h: h, kind: EntryMessage, key: h.id, text: text, ver: ver}, nil
	}
	return inboxItem{}, nil
}
