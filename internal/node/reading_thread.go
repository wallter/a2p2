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
	return m.readThread(ctx, room, root, wholeThread, "", ViewOpts{})
}

type threadScope uint8

const (
	wholeThread threadScope = iota
	belowMessage
	selectByRoot
)

func (v *roomView) fullThread(root string) ([]Entry, error) {
	var out []Entry
	// Cache the whole snapshot before resolving parent previews.
	var messages []*rec
	err := v.rd.ReadThread(v.room, root, func(h store.ReadRecord, referenced bool) {
		messages = append(messages, v.cacheMessage(h, referenced))
	})
	if err != nil {
		return nil, err
	}
	for _, x := range messages {
		if v.hidden(x.author) || !inThread(x, root) {
			continue
		}
		e, err := v.threadEntry(x)
		if err != nil {
			return nil, err
		}
		if e != nil {
			out = append(out, *e)
		}
	}
	return out, nil
}

// Apply the same membership rule to the anchor and the displayed rows.
// An unresolved parent still permits a reply in the root thread (G3).
func inThread(h *rec, root string) bool {
	return h != nil && h.f.Kind == core.KindMessage &&
		(h.id == root || h.f.Thread == root && h.effect != store.EffectBadReference)
}

// readThread reads the visible suffix of a thread or branch. Check the anchor
// against the same snapshot as its successors: a withdrawn message or one
// whose current text is unavailable is not a valid continuation.
func (m *Machine) readThread(ctx context.Context, room, root string, scope threadScope, after string, opts ViewOpts) ([]Entry, error) {
	var out []Entry
	var needsSort bool
	err := m.viewWith(ctx, room, (*roomView).loadForEntries, func(v *roomView) error {
		r, err := v.get(root)
		if err != nil {
			return err
		}
		// The surface requires a held ID. Machine.Thread and Branch
		// also support missing roots. A hidden root still determines
		// the scope, but only get's visible result may be rendered.
		branch := scope == belowMessage
		if scope == selectByRoot {
			held := v.byID[root]
			if held == nil {
				return ErrNotHeld
			}
			branch = held.f.Thread != ""
		}
		if r != nil && r.f.Kind != core.KindMessage {
			if after != "" {
				return threadAnchorError(after)
			}
			return nil
		}
		if !branch && after == "" && opts.MinEntryBytes == nil {
			needsSort = true
			out, err = v.fullThread(root)
			return err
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
			item, err := v.threadItem(a)
			if err != nil {
				return err
			}
			if item.h == nil {
				return threadAnchorError(after)
			}
			start = store.Place{Created: a.f.Created, Author: a.author, Seq: a.f.Seq, ID: a.id}
		}
		window := opts.window()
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
			return window.more(entry, len(out)), nil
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
	if needsSort {
		sortEntries(out)
	}
	return out, err
}

// Branch returns the message under and the replies below it, to any depth,
// following only replies whose parent and thread check out. When under is
// not held, the replies naming it are still listed, its parent marked
// missing (D10). A reply below a reply this machine does not hold is not
// reached, and appears only in Thread (gap G3). It marks nothing.
func (m *Machine) Branch(ctx context.Context, room, under string) ([]Entry, error) {
	return m.readThread(ctx, room, under, belowMessage, "", ViewOpts{})
}

// sortEntries orders a view for a reader (the model's sortEntries): by
// created time; entries of one time by author, so that an author's own are
// in the order written (their position) and the order is the same on every
// read and every machine; then by id, which only orders one author's
// entries of one time at one position in two streams (after a restore).
// Every field compared is signed. ReadHistory visits these places in reverse.
func sortEntries(es []Entry) {
	if len(es) < 2 {
		return
	}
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
