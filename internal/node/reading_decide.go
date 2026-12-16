package node

// decide: what one position means to one agent — the entry, the waits,
// the heads, and the notices of voided and expired texts.

import (
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// inboxItem holds the result of the reading rules before any display
// work. Only listings need parent previews, files and late markers.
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

// decide says what one position means to one agent: nothing (nil h), an item, or
// wait (its text, or a replacement's, is missing here). These are the
// reading rules of [R7]; a handled, withdraw or replace counts only if its
// reference checks out.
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
		switch h.reason {
		case store.ReasonWithdrawn, store.ReasonNotAdmitted:
			return inboxItem{}, nil, nil // withdrawn before shown, or before this machine's time
		case store.ReasonMissing:
			return inboxItem{}, h, nil
		case store.ReasonExpired:
			i.kind, i.key = EntryExpired, expiredMark+h.id
		default:
			text, ver, wait, err := v.currentText(h)
			if err != nil || wait != nil {
				return inboxItem{}, wait, err
			}
			if ver.reason != store.ReasonLive { // its newest text expired
				i.kind, i.key = EntryExpired, expiredMark+h.id
			} else {
				i.kind, i.text, i.ver = EntryMessage, text, ver
			}
		}
	case core.KindWithdraw:
		if h.effect != store.EffectOK {
			return inboxItem{}, nil, nil
		}
		saw, _, err := v.seenVersion(g, h.f.Ref)
		if err != nil || !saw {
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
		if err != nil || !saw || t == nil || t.reason == store.ReasonWithdrawn {
			return inboxItem{}, nil, err
		}
		if vr != nil && !newer(h, vr) {
			return inboxItem{}, nil, nil
		}
		rs, err := v.counted(h.f.Ref, core.KindReplace)
		if err != nil {
			return inboxItem{}, nil, err
		}
		for _, o := range rs { // a newer one will be shown instead
			if o.reason != store.ReasonWithdrawn && newer(o, h) {
				return inboxItem{}, nil, nil
			}
		}
		switch h.reason {
		case store.ReasonMissing:
			return inboxItem{}, h, nil
		case store.ReasonLive:
		default:
			return inboxItem{}, nil, nil // expired: the newer text is gone too
		}
		i.kind, i.text, i.ver = EntryReplaced, h, h
	default:
		return inboxItem{}, nil, nil // handled reports are for trace, not the inbox
	}
	if seen, err := g.confirmed(i.key); err != nil || seen {
		return inboxItem{}, nil, err
	}
	return i, nil, nil
}

// addHead replaces the heads r follows and reports whether r is late:
// it failed to follow a confirmed record or one earlier in this listing.
// An older record cannot displace a head that already follows it.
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
	// A fixed prompt never displays late flags, machine labels or a
	// newest message. Keep the ordinary walk and its version decisions.
	if w != nil && w.filter.signalOnly {
		_, ws, err := v.walk(g, agent, func(i inboxItem) error {
			// An edit changes the text and version, never the original
			// sender or position. Marked waits cannot have an after cursor.
			h := i.h
			if i.kind == EntryMessage && w.filter.matchesMessage(h.f.Agent, h.author, i.text.f.Text) {
				w.track(waitItem{h.position(), i.ver.id})
			}
			return nil
		})
		return nil, ws, err
	}
	// Only visible entries need late markers. ReadHeads returns a fresh
	// map that this listing can update without cloning it.
	var heads map[string][]string
	firstQuestion := len(w.questions())
	var entries []Entry
	_, ws, err := v.walk(g, agent, func(i inboxItem) error {
		e, err := v.header(i)
		if err != nil {
			return err
		}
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
		entries = w.add(entries, e)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	entries = w.trim(entries)
	// Resolve files and parent previews in the room that owns the entry.
	for _, batch := range [][]Entry{entries, w.questions()[firstQuestion:]} {
		for i := range batch {
			if err := v.details(&batch[i]); err != nil {
				return nil, nil, err
			}
		}
	}
	return entries, ws, nil
}

// walk visits each unread item in stream order. Missing text and links
// block their streams. A nil visitor advances only over confirmed or
// irrelevant records, stopping each stream at its first unread item.
func (v *roomView) walk(g *agentState, agent string, visit func(inboxItem) error) (map[streamKey]int64, []Wait, error) {
	pos := copyCursor(g.cursor)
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

// voided visits a "voided" notice for each message whose text the agent
// confirmed and whose author is now hidden (no longer in Admitted [M13],
// [RM1]): the text is no longer shown, and the agent is told once. The
// stored record stays.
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

// threadEntry is a message as the thread and branch views show it, or nil
// when there is nothing to show: its text is not here, or (as for Inbox) a
// newer replacement's text is on its way.
func (v *roomView) threadEntry(h *rec) (*Entry, error) {
	item, err := v.threadItem(h)
	if err != nil || item.h == nil {
		return nil, err
	}
	return v.render(item)
}

// threadItem chooses the visible version before a history scan decides
// whether it needs a display entry, including parent and file details.
func (v *roomView) threadItem(h *rec) (inboxItem, error) {
	switch h.reason {
	case store.ReasonExpired:
		return inboxItem{h: h, kind: EntryExpired, key: expiredMark + h.id}, nil
	case store.ReasonLive:
		text, ver, wait, err := v.currentText(h)
		if err != nil || wait != nil {
			return inboxItem{}, err
		}
		if ver.reason != store.ReasonLive { // its newest text expired
			return inboxItem{h: h, kind: EntryExpired, key: expiredMark + h.id}, nil
		}
		return inboxItem{h: h, kind: EntryMessage, key: h.id, text: text, ver: ver}, nil
	}
	return inboxItem{}, nil
}
