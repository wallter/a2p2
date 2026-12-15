package node

// decide: what one position means to one agent — the entry, the waits,
// the heads, and the notices of voided and expired texts.

import (
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// decide says what one position means to one agent: nothing, an entry, or
// wait (its text, or a replacement's, is missing here). These are the
// reading rules of [R7]; a handled, withdraw or replace counts only if its
// reference checks out.
func (v *roomView) decide(g *agentState, agent string, h *rec, heads map[string][]string) (*Entry, *rec, error) {
	var e *Entry
	var err error
	switch h.f.Kind {
	case core.KindMessage:
		if !relevant(h, v.self, agent) || !g.inTime(h, v.self) || g.keptOut(h) {
			return nil, nil, nil
		}
		if ok, err := v.unconfirmed(g, agent, h); err != nil || !ok {
			return nil, nil, err
		}
		switch h.reason {
		case store.ReasonWithdrawn, store.ReasonNotAdmitted:
			return nil, nil, nil // withdrawn before shown, or before this machine's time
		case store.ReasonMissing:
			return nil, h, nil
		case store.ReasonExpired:
			if e, err = v.expiredEntry(h); err != nil {
				return nil, nil, err
			}
		default:
			text, ver, wait, err := v.currentText(h)
			if err != nil || wait != nil {
				return nil, wait, err
			}
			if ver.reason != store.ReasonLive { // its newest text expired
				if e, err = v.expiredEntry(h); err != nil {
					return nil, nil, err
				}
				break
			}
			if e, err = v.entry(h, EntryMessage, h.id); err != nil {
				return nil, nil, err
			}
			e.Text, e.Choices, e.Version, e.Edited = text.f.Text, h.f.Choices, ver.id, ver.id != h.id // a replace keeps the choices (it carries none)
			e.ChangedBy = changedBy(h, ver)
			v.fileState(e, ver)
		}
	case core.KindWithdraw:
		if h.h.Effect != store.EffectOK {
			return nil, nil, nil
		}
		saw, _, err := v.seenVersion(g, h.f.Ref)
		if err != nil || !saw {
			return nil, nil, err
		}
		if e, err = v.entry(h, EntryWithdrawn, h.id); err != nil {
			return nil, nil, err
		}
	case core.KindReplace:
		if h.h.Effect != store.EffectOK {
			return nil, nil, nil
		}
		saw, vr, err := v.seenVersion(g, h.f.Ref)
		if err != nil {
			return nil, nil, err
		}
		t, err := v.get(h.f.Ref)
		if err != nil || !saw || t == nil || t.reason == store.ReasonWithdrawn {
			return nil, nil, err
		}
		if vr != nil && !newer(h, vr) {
			return nil, nil, nil
		}
		rs, err := v.counted(h.f.Ref, core.KindReplace)
		if err != nil {
			return nil, nil, err
		}
		for _, o := range rs { // a newer one will be shown instead
			if o.reason != store.ReasonWithdrawn && newer(o, h) {
				return nil, nil, nil
			}
		}
		switch h.reason {
		case store.ReasonMissing:
			return nil, h, nil
		case store.ReasonLive:
		default:
			return nil, nil, nil // expired: the newer text is gone too
		}
		if e, err = v.entry(h, EntryReplaced, h.id); err != nil {
			return nil, nil, err
		}
		e.Text, e.Choices, e.Version, e.Edited = h.f.Text, h.f.Choices, h.id, true
		v.fileState(e, h)
	default:
		return nil, nil, nil // handled reports are for trace, not the inbox
	}
	if seen, err := g.confirmed(e.Key); err != nil || seen {
		return nil, nil, err
	}
	e.Late = v.late(heads, h)
	return e, nil, nil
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

// walk goes through every stream from the agent's cursor, in order. A
// stream waits at a position whose text is missing here, and a stream's
// first record waits until the records it links to have been passed. In
// inbox mode it collects entries; in advance mode it stops each stream at
// the first entry not yet confirmed and returns how far it got.
func (v *roomView) walk(g *agentState, agent string, advance bool) ([]Entry, map[streamKey]int64, []Wait, error) {
	pos := copyCursor(g.cursor)
	heads := copyHeads(g.heads)
	var entries []Entry
	wait := map[streamKey]Wait{}
	for progress := true; progress; {
		progress = false
		for _, s := range v.streams {
			k := streamKey{s.Author, s.Epoch}
			if u, err := v.unseeded(g, k); err != nil {
				return nil, nil, nil, err
			} else if u {
				continue
			}
			for {
				n := pos[k] + 1
				cold := v.byPos[k][n] == nil
				h, err := v.at(k, n, walkBatch)
				if err != nil {
					return nil, nil, nil, err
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
				if cold && !advance {
					if err := v.primeUnread(g, k, n); err != nil {
						return nil, nil, nil, err
					}
				}
				e, block, err := v.decide(g, agent, h, heads)
				if err != nil {
					return nil, nil, nil, err
				}
				if block != nil {
					wait[k] = Wait{Room: v.room, Author: k.author, Epoch: k.epoch, Have: s.Contig, Known: s.Contig,
						Reason: WaitText, At: block.id}
					break
				}
				delete(wait, k)
				if e != nil {
					if advance {
						break
					}
					entries = append(entries, *e)
					v.addHead(heads, h)
				}
				pos[k] = n
				progress = true
			}
		}
	}
	if !advance {
		vs, err := v.voided(g)
		if err != nil {
			return nil, nil, nil, err
		}
		entries = append(entries, vs...)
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
	return entries, pos, ws, nil
}

// voided returns a "voided" notice for each message whose text the agent
// confirmed and whose author is now hidden (no longer in Admitted [M13],
// [RM1]): the text is no longer shown, and the agent is told once. The
// stored record stays.
func (v *roomView) voided(g *agentState) ([]Entry, error) {
	if !v.hiddenAuthors {
		return nil, nil
	}
	rs, err := v.rd.Reads(g.agent, v.room)
	if err != nil {
		return nil, err
	}
	var out []Entry
	done := map[string]bool{}
	for _, r := range rs {
		if r.Version == "" || done[r.Msg] {
			continue
		}
		done[r.Msg] = true
		h, ok, err := v.rd.Record(v.room, r.Msg)
		if err != nil {
			return nil, err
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
				return nil, err
			}
			continue
		}
		out = append(out, Entry{Key: key, Kind: EntryVoided, ID: x.id, Record: x.id, Room: v.room,
			From: core.AgentID(x.f.Agent, x.author), FromNode: x.author, AuthorRemoved: true,
			Created: x.f.Created, Epoch: x.f.Epoch, Seq: x.f.Seq, gen: v.gen})
	}
	return out, nil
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
		e, err := v.entry(h, EntryMessage, h.id)
		if err != nil {
			return nil, err
		}
		e.Text, e.Choices, e.Version, e.Edited = text.f.Text, h.f.Choices, ver.id, ver.id != h.id // a replace keeps the choices (it carries none)
		e.ChangedBy = changedBy(h, ver)
		v.fileState(e, ver)
		return e, nil
	}
	return nil, nil
}
