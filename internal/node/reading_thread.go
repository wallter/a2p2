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
			if v.hidden(x.author) || x.id != root && x.h.Effect == store.EffectBadReference {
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
