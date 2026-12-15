package node

// Thread and Branch: the messages above and below one message, in the
// order a reader sees them.

import (
	"context"
	"sort"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// Thread returns the messages of the thread started by root, root
// included, oldest first: root, if held, must be a message, and a reply
// counts unless its parent or thread is known not to check out (one whose
// parent is not held yet is listed, gap G3). Withdrawn messages, messages
// whose text is not here, and messages whose newest text is still on its
// way (Inbox waits for it) are left out. It marks nothing.
func (m *Machine) Thread(ctx context.Context, room, root string) ([]Entry, error) {
	var out []Entry
	err := m.view(ctx, room, func(v *roomView) error {
		r, err := v.get(root)
		if err != nil || r != nil && r.f.Kind != core.KindMessage {
			return err
		}
		hs, err := v.rd.ByThread(room, root)
		if err != nil {
			return err
		}
		for _, h := range hs {
			x := v.keep(h)
			if v.hidden(x.author) || !inThread(x, root) {
				continue
			}
			e, err := v.threadEntry(x)
			if err != nil {
				return err
			}
			if e != nil {
				out = append(out, *e)
			}
		}
		return nil
	})
	sortEntries(out)
	return out, err
}

// Apply the same membership rule to the anchor and the displayed rows.
// An unresolved parent still permits a reply in the root thread (G3).
func inThread(h *rec, root string) bool {
	return h != nil && h.f.Kind == core.KindMessage &&
		(h.id == root || h.f.Thread == root && h.h.Effect != store.EffectBadReference)
}

// threadPage reads the visible suffix of a root thread. Check the anchor
// against the same snapshot as its successors: a withdrawn message or one
// whose current text is unavailable is not a valid continuation.
func (m *Machine) threadPage(ctx context.Context, room, root, after string, opts ViewOpts) ([]Entry, error) {
	var out []Entry
	err := m.view(ctx, room, func(v *roomView) error {
		r, err := v.get(root)
		if err != nil {
			return err
		}
		if r != nil && r.f.Kind != core.KindMessage {
			if after != "" {
				return threadAnchorError(after)
			}
			return nil
		}
		var start store.Place
		if after != "" {
			a, err := v.get(after)
			if err != nil {
				return err
			}
			if !inThread(a, root) {
				return threadAnchorError(after)
			}
			entry, err := v.threadEntry(a)
			if err != nil {
				return err
			}
			if entry == nil {
				return threadAnchorError(after)
			}
			start = store.PlaceOf(a.h.Record)
		}
		left := opts.MaxBytes
		return v.rd.WalkThreadIDs(room, root, start, func(id string) (bool, error) {
			h, err := v.get(id)
			if err != nil {
				return false, err
			}
			if !inThread(h, root) {
				return true, nil
			}
			entry, err := v.threadEntry(h)
			if err != nil || entry == nil {
				return true, err
			}
			out = append(out, *entry)
			// Keep the first entry that proves the page cannot fit. FitPage
			// still measures exact JSON and knows there is another page.
			if opts.MinEntryBytes == nil || opts.MaxBytes == 0 {
				return true, nil
			}
			left -= opts.MinEntryBytes(*entry)
			// An oversized first message still needs a lookahead: its
			// retry size includes a continuation note only if another
			// visible message follows.
			return left >= 0 || len(out) == 1, nil
		})
	})
	return out, err
}

// Branch returns the message under and the replies below it, to any depth,
// following only replies whose parent and thread check out. When under is
// not held, the replies naming it are still listed, its parent marked
// missing (D10). A reply below a reply this machine does not hold is not
// reached, and appears only in Thread (gap G3). It marks nothing.
func (m *Machine) Branch(ctx context.Context, room, under string) ([]Entry, error) {
	var out []Entry
	err := m.view(ctx, room, func(v *roomView) error {
		u, err := v.get(under)
		if err != nil || u != nil && u.f.Kind != core.KindMessage {
			return err
		}
		// Not held: its replies still name it, so they are listed with the
		// parent marked missing (D10); they wait as unresolved.
		queue := []string{under}
		done := map[string]bool{}
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			if done[id] {
				continue
			}
			done[id] = true
			x, err := v.get(id)
			if err != nil {
				return err
			}
			if x != nil {
				e, err := v.threadEntry(x)
				if err != nil {
					return err
				}
				if e != nil {
					out = append(out, *e)
				}
			}
			kids, err := v.rd.ByParent(room, id)
			if err != nil {
				return err
			}
			for _, k := range kids {
				ok := k.Effect == store.EffectOK || k.Effect == store.EffectUnresolved && x == nil
				if c := v.keep(k); ok && !v.hidden(c.author) {
					queue = append(queue, c.id)
				}
			}
		}
		return nil
	})
	sortEntries(out)
	return out, err
}

// sortEntries orders a view for a reader (the model's sortEntries): by
// created time; entries of one time by author, so that an author's own are
// in the order written (their position) and the order is the same on every
// read and every machine; then by id, which only orders one author's
// entries of one time at one position in two streams (after a restore).
// Every field compared is signed. It is store.MessagesBefore's order.
func sortEntries(es []Entry) {
	sort.SliceStable(es, func(i, j int) bool { return entryBefore(es[i], es[j]) })
}

func entryBefore(a, b Entry) bool {
	switch {
	case !a.Created.Equal(b.Created):
		return a.Created.Before(b.Created)
	case a.FromNode != b.FromNode:
		return a.FromNode < b.FromNode
	case a.Seq != b.Seq:
		return a.Seq < b.Seq
	}
	return a.Record < b.Record
}
