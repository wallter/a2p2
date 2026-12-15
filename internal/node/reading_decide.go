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

func (v *roomView) render(i inboxItem) (*Entry, error) {
	h := i.h
	switch i.kind {
	case EntryExpired:
		return v.expiredEntry(h)
	case EntryVoided:
		return &Entry{Key: i.key, Kind: i.kind, ID: h.id, Record: h.id, Room: v.room,
			From: core.AgentID(h.f.Agent, h.author), FromNode: h.author, AuthorRemoved: true,
			Created: h.f.Created, Epoch: h.f.Epoch, Seq: h.f.Seq, gen: v.gen}, nil
	}
	e, err := v.entry(h, i.kind, i.key)
	if err != nil || i.ver == nil {
		return e, err
	}
	e.Text, e.Choices, e.Version = i.text.f.Text, h.f.Choices, i.ver.id
	e.Edited = i.kind == EntryReplaced || i.ver.id != h.id
	if i.kind == EntryMessage {
		e.ChangedBy = changedBy(h, i.ver)
	}
	v.fileState(e, i.ver)
	return e, nil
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
		if h.h.Effect != store.EffectOK {
			return inboxItem{}, nil, nil
		}
		saw, _, err := v.seenVersion(g, h.f.Ref)
		if err != nil || !saw {
			return inboxItem{}, nil, err
		}
		i.kind = EntryWithdrawn
	case core.KindReplace:
		if h.h.Effect != store.EffectOK {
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

// late reports whether r fails to follow some record of its author the
// agent already confirmed or was shown in this listing.
func (v *roomView) late(heads map[string][]string, r *rec) bool {
	for _, id := range heads[r.author] {
		if h, _ := v.get(id); h != nil && !v.descends(r, h) {
			return true
		}
	}
	return false
}

// addHead records that r was shown: it replaces the heads it follows.
func (v *roomView) addHead(heads map[string][]string, r *rec) {
	var keep []string
	for _, id := range heads[r.author] {
		h, _ := v.get(id)
		if h != nil && !v.descends(r, h) && !v.descends(h, r) {
			keep = append(keep, id)
		} else if h != nil && v.descends(h, r) {
			return // already behind a shown record
		}
	}
	heads[r.author] = append(keep, r.id)
}

func (v *roomView) listing(g *agentState, agent string) ([]Entry, []Wait, error) {
	heads := copyHeads(g.heads)
	var entries []Entry
	_, ws, err := v.walk(g, agent, func(i inboxItem) error {
		e, err := v.render(i)
		if err != nil {
			return err
		}
		if i.kind != EntryVoided {
			e.Late = v.late(heads, i.h)
			v.addHead(heads, i.h)
		}
		entries = append(entries, *e)
		return nil
	})
	if err != nil {
		return nil, nil, err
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
				n := pos[k] + 1
				cold := v.byPos[k][n] == nil
				h, err := v.at(k, n, walkBatch)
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

// expiredEntry is the expired notice of message h, whose text, or whose
// newest replacement's text, expired here: Edited when it was replaced.
// It shows no text, so it names no writer of one (ChangedBy is empty).
func (v *roomView) expiredEntry(h *rec) (*Entry, error) {
	e, err := v.entry(h, EntryExpired, expiredMark+h.id)
	if err != nil {
		return nil, err
	}
	_, ver, _, err := v.currentText(h)
	if err != nil {
		return nil, err
	}
	e.Edited = ver.id != h.id
	return e, nil
}

// threadEntry is a message as the thread and branch views show it, or nil
// when there is nothing to show: its text is not here, or (as for Inbox) a
// newer replacement's text is on its way.
func (v *roomView) threadEntry(h *rec) (*Entry, error) {
	switch h.reason {
	case store.ReasonExpired:
		return v.expiredEntry(h)
	case store.ReasonLive:
		text, ver, wait, err := v.currentText(h)
		if err != nil || wait != nil {
			return nil, err
		}
		if ver.reason != store.ReasonLive { // its newest text expired
			return v.expiredEntry(h)
		}
		return v.render(inboxItem{h: h, kind: EntryMessage, key: h.id, text: text, ver: ver})
	}
	return nil, nil
}
