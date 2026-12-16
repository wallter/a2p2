package node

// Thread and Branch: the messages above and below one message, in the
// order a reader sees them.

import (
	"context"
	"sort"
	"time"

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
		// Cache the whole snapshot before resolving parent previews.
		var messages []*rec
		err = v.rd.ReadThread(room, root, func(h store.ReadRecord, referenced bool) {
			messages = append(messages, v.cacheMessage(h, referenced))
		})
		if err != nil {
			return err
		}
		for _, x := range messages {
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
		(h.id == root || h.f.Thread == root && h.effect != store.EffectBadReference)
}

// threadPage reads the visible suffix of a thread or branch. Check the anchor
// against the same snapshot as its successors: a withdrawn message or one
// whose current text is unavailable is not a valid continuation.
func (m *Machine) threadPage(ctx context.Context, room, root, after string, branch bool, opts ViewOpts) ([]Entry, error) {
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
			if a == nil || a.f.Kind != core.KindMessage || (!branch && !inThread(a, root)) {
				return threadAnchorError(after)
			}
			entry, err := v.threadEntry(a)
			if err != nil {
				return err
			}
			if entry == nil {
				return threadAnchorError(after)
			}
			start = store.Place{Created: a.f.Created, Author: a.author, Seq: a.f.Seq, ID: a.id}
		}
		left := opts.MaxBytes
		visit := func(id string) (bool, error) {
			h, err := v.get(id)
			if err != nil {
				return false, err
			}
			if h == nil || (!branch && !inThread(h, root)) {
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
		}
		if !branch {
			return v.rd.WalkThreadIDs(room, root, start, visit)
		}
		// The inclusive seek must start at the requested message. A
		// sibling can have the same thread id without being reachable.
		pending := after != ""
		err = v.rd.WalkBranchIDs(room, root, v.self, r == nil, start, func(id string) (bool, error) {
			if pending {
				if id != after {
					return false, threadAnchorError(after)
				}
				pending = false
				return true, nil
			}
			return visit(id)
		})
		if err == nil && pending {
			return threadAnchorError(after)
		}
		return err
	})
	return out, err
}

// Branch returns the message under and the replies below it, to any depth,
// following only replies whose parent and thread check out. When under is
// not held, the replies naming it are still listed, its parent marked
// missing (D10). A reply below a reply this machine does not hold is not
// reached, and appears only in Thread (gap G3). It marks nothing.
func (m *Machine) Branch(ctx context.Context, room, under string) ([]Entry, error) {
	return m.threadPage(ctx, room, under, "", true, ViewOpts{})
}

// sortEntries orders a view for a reader (the model's sortEntries): by
// created time; entries of one time by author, so that an author's own are
// in the order written (their position) and the order is the same on every
// read and every machine; then by id, which only orders one author's
// entries of one time at one position in two streams (after a restore).
// Every field compared is signed. ReadHistory visits these places in reverse.
func sortEntries(es []Entry) {
	sort.SliceStable(es, func(i, j int) bool { return entryBefore(es[i], es[j]) })
}

func entryBefore(a, b Entry) bool { return a.position().before(b.position()) }

// entryPosition is the signed ordering information needed even when
// a wait discards the rest of the message.
type entryPosition struct {
	created time.Time
	author  string
	seq     int64
	record  string
}

func (r *rec) position() entryPosition {
	return entryPosition{r.f.Created, r.author, r.f.Seq, r.id}
}

func (e *Entry) position() entryPosition {
	return entryPosition{e.Created, e.FromNode, e.Seq, e.Record}
}

func (a entryPosition) before(b entryPosition) bool {
	switch {
	case !a.created.Equal(b.created):
		return a.created.Before(b.created)
	case a.author != b.author:
		return a.author < b.author
	case a.seq != b.seq:
		return a.seq < b.seq
	}
	return a.record < b.record
}
