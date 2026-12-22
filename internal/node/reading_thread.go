package node

import (
	"cmp"
	"context"
	"sort"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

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

func inThread(h *rec, root string) bool {
	return h != nil && h.f.Kind == core.KindMessage &&
		(h.id == root || h.f.Thread == root && h.effect != store.EffectBadReference)
}

func (m *Machine) readThread(ctx context.Context, room, root string, scope threadScope, after string, opts ViewOpts) ([]Entry, error) {
	var out []Entry
	var needsSort bool
	err := m.viewWith(ctx, room, (*roomView).loadForEntries, func(v *roomView) error {
		r, err := v.get(root)
		if err != nil {
			return err
		}

		branch := scope == belowMessage
		if scope == selectByRoot {
			held := v.byID[root]
			if held == nil {
				return ErrNotHeld
			}
			branch = held.f.Thread != ""
		}
		if r != nil && r.f.Kind != core.KindMessage {
			if id := cmp.Or(after, opts.Before); id != "" {
				return threadAnchorError(id)
			}
			return nil
		}
		if !branch && after == "" && opts.MinEntryBytes == nil {
			needsSort = true
			out, err = v.fullThread(root)
			return err
		}
		// anchor is a message the view can show, which after and before name.
		// That a branch holds it is checked by walking from its place.
		anchor := func(id string) (*rec, store.Place, error) {
			a, err := v.get(id)
			if err != nil {
				return nil, store.Place{}, err
			}
			if a == nil || a.f.Kind != core.KindMessage || (!branch && !inThread(a, root)) {
				return nil, store.Place{}, threadAnchorError(id)
			}
			item, err := v.threadItem(a)
			if err == nil && item.h == nil {
				err = threadAnchorError(id)
			}
			return a, store.Place{Created: a.f.Created, Author: a.author, Seq: a.f.Seq, ID: a.id}, err
		}
		var start store.Place
		if after != "" {
			if _, start, err = anchor(after); err != nil {
				return err
			}
		}
		var end *entryPosition
		if opts.Before != "" {
			b, place, err := anchor(opts.Before)
			if err != nil {
				return err
			}
			if branch {
				held := false
				if err := v.rd.WalkBranchIDs(room, root, v.self, r == nil, place, func(id string) (bool, error) {
					held = id == b.id
					return false, nil
				}); err != nil {
					return err
				}
				if !held {
					return threadAnchorError(opts.Before)
				}
			}
			p := b.position()
			end = &p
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
			if end != nil && !h.position().before(*end) {
				return false, nil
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

func (m *Machine) Branch(ctx context.Context, room, under string) ([]Entry, error) {
	return m.readThread(ctx, room, under, belowMessage, "", ViewOpts{})
}

func sortEntries(es []Entry) {
	if len(es) < 2 {
		return
	}
	sort.SliceStable(es, func(i, j int) bool { return entryBefore(es[i], es[j]) })
}

func entryBefore(a, b Entry) bool { return a.position().before(b.position()) }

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
