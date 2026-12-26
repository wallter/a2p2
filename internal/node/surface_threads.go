package node

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func (s *Surface) Thread(ctx context.Context, agent, id, after string) ([]Entry, error) {
	label, err := s.label(agent)
	if err != nil {
		return nil, err
	}
	es, err := s.LookAtThread(ctx, id, after)
	if err == nil {
		_, err = s.showed(ctx, label, es, false)
	}
	return es, err
}

// LookAtThread is Thread for no agent: it records nothing as shown.
func (s *Surface) LookAtThread(ctx context.Context, id, after string) ([]Entry, error) {
	return s.threadAfter(ctx, ViewOpts{Thread: id, After: after})
}

func threadAnchorError(after string) error {
	return codedErr(ErrorNotFound, "message %s is not in this thread here: give the id of a message the thread view showed", after)
}

func (s *Surface) threadAfter(ctx context.Context, opts ViewOpts) ([]Entry, error) {
	id, after := opts.Thread, opts.After
	before := opts.Before
	if err := s.resolveIDs(ctx, &id, &after, &before); err != nil {
		return nil, err
	}
	_, after = cutNotice(after)
	_, opts.Before = cutNotice(before)
	_, id = cutNotice(id)
	room, err := s.roomOf(ctx, id)
	if err != nil {
		return nil, err
	}
	es, err := s.m.readThread(ctx, room, id, selectByRoot, after, opts)
	return s.withLabels(ctx, es, err)
}

// Page lists the newest messages of a room, or of every room if room is empty,
// with match only those that contain it. They are only of the authors that from names
// (LABEL or LABEL@MACHINE, as in an inbox), and only as many of the newest as
// fit says one page holds. cut reports that fit left some out.
func (s *Surface) Page(ctx context.Context, agent, room, match, before string, limit int, from []string, fit func([]Entry) int) (es []Entry, cut bool, err error) {
	es, err = s.history(ctx, agent, room, limit, histRead{before: before, match: match, all: room == "",
		mark: true, from: from, fit: fit, cut: &cut})
	return es, cut, err
}

type histRead struct {
	before string
	at     store.Place // of before, set by history
	match  string
	all    bool
	mark   bool
	window viewWindow
	from   []string
	only   []fromSel // from, resolved
	fit    func([]Entry) int
	cut    *bool
}

// errNotWanted leaves a message out of a history, and out of its count.
var errNotWanted = errors.New("not wanted")

func (s *Surface) history(ctx context.Context, agent, room string, limit int, r histRead) ([]Entry, error) {
	limit, err := historyLimit(limit)
	if err != nil {
		return nil, err
	}
	var rs []store.LogRoom
	if !r.all {

		if room == "" {
			room = LocalLabel
		}
		if rs, err = s.rooms(ctx, room); err != nil {
			return nil, err
		}
	}
	label := ""
	if agent != "" {
		if label, err = s.label(agent); err != nil {
			return nil, err
		}
	}
	if err := s.resolveIDs(ctx, &r.before); err != nil {
		return nil, err
	}
	if r.all {

		if rs, err = s.readRooms(ctx, ""); err != nil {
			return nil, err
		}
	}
	r.match = strings.ToLower(r.match)
	if len(r.from) > 0 {
		scope := room
		if r.all {
			scope = ""
		}
		if r.only, err = s.fromSelectors(ctx, r.from, scope, nil); err != nil {
			return nil, err
		}
	}
	if r.before != "" {
		beforeRoom := ""
		if !r.all {
			beforeRoom = rs[0].ID
		}
		if r.at, err = s.placeBefore(ctx, beforeRoom, r.before); err != nil {
			return nil, err
		}
	}
	nodes := map[string]bool{}
	var out []Entry
	for _, room := range rs {
		es, err := s.roomHistory(ctx, label, room.ID, limit, r, nodes)
		if err != nil {
			return nil, err
		}

		out = newestHistory(out, es, limit)
	}
	if len(out) == 0 {
		return out, nil
	}
	var labels map[string]string
	if r.all {
		labels = s.shownLabels(rs)
	} else {
		labels = map[string]string{rs[0].ID: rs[0].Label}
	}
	if err := s.labelEntriesWith(ctx, labels, slices.Collect(maps.Keys(nodes)), out); err != nil {
		return nil, err
	}
	if err := s.markShortShared(ctx, out); err != nil {
		return nil, err
	}

	if r.fit != nil {
		if n := r.fit(out); n < len(out) {
			out, *r.cut = out[len(out)-n:], true
		}
	}

	if label != "" && r.mark {
		if _, err := s.showed(ctx, label, out, false); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// placeBefore is where a history that goes back from before starts: that
// message's place, in room or, when every room is read, in its own room. The
// order of places is one for all rooms.
func (s *Surface) placeBefore(ctx context.Context, room, before string) (at store.Place, err error) {
	if room == "" {
		room, err = s.roomOf(ctx, before)
		if errors.Is(err, ErrNotHeld) {
			return at, codedErr(ErrorNotFound, "message %q is not held here", before)
		}
		if err != nil {
			return at, err
		}
	}
	err = s.m.viewWith(ctx, room, (*roomView).loadForEntries, func(v *roomView) error {
		h, err := placeOf(v, room, before, "the room's history")
		if err == nil {
			at = store.PlaceOf(h.Record)
		}
		return err
	})
	return at, err
}

func newestHistory(a, b []Entry, limit int) []Entry {
	if len(a) == 0 {
		return b[max(0, len(b)-limit):]
	}
	if len(b) == 0 {
		return a[max(0, len(a)-limit):]
	}
	out := make([]Entry, min(limit, len(a)+len(b)))
	for i := len(out) - 1; i >= 0; i-- {
		if len(b) == 0 || len(a) != 0 && entryBefore(b[len(b)-1], a[len(a)-1]) {
			out[i], a = a[len(a)-1], a[:len(a)-1]
		} else {
			out[i], b = b[len(b)-1], b[:len(b)-1]
		}
	}
	return out
}

func (s *Surface) roomHistory(ctx context.Context, label, id string, limit int, r histRead, nodes map[string]bool) ([]Entry, error) {
	var out []Entry
	err := s.m.viewWith(ctx, id, (*roomView).loadForEntries, func(v *roomView) error {
		var g *agentState
		if label != "" {
			if err := v.requireAgent(label); err != nil {
				return s.notRegistered(label, err)
			}
			var err error
			if g, err = v.agent(label); err != nil {
				return err
			}
		}
		full := false
		_, err := v.walkHistory(r.at, limit, r.match, func(item inboxItem) error {
			e, err := v.header(item)
			if err != nil {
				return err
			}

			if len(r.from) > 0 && !fromMatches(e.From, e.FromNode, r.only) {
				return errNotWanted
			}
			e.addNodes(nodes)
			if full {
				return nil
			}
			if err := v.details(&e); err != nil {
				return err
			}
			if g != nil {
				if e.Skipped, err = v.skippedFor(g, label, item.h); err != nil {
					return err
				}
			}
			out = append(out, e)
			full = !r.window.more(&e, len(out))
			return nil
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	slices.Reverse(out)
	return out, nil
}

func (v *roomView) walkHistory(at store.Place, limit int, want string, visit func(inboxItem) error) (int, error) {
	type candidate struct {
		h          *rec
		referenced bool
	}
	var page []candidate
	matches := func(text string) bool { return want == "" || strings.Contains(strings.ToLower(text), want) }
	n, batch := 0, limit
	for n < limit {
		scanned := 0
		page = page[:0]
		passed := func(p store.Place) {
			scanned++
			at = p
		}
		err := v.rd.SearchHistory(v.room, at, batch, want, passed, func(h store.ReadRecord, referenced bool) {
			scanned++
			at = store.Place{Created: h.Fields.Created, Author: h.Author, Seq: h.Fields.Seq, ID: h.ID}

			if v.hidden(h.Author) || !referenced && !matches(h.Fields.Text) {
				return
			}
			page = append(page, candidate{v.cacheMessage(h, referenced), referenced})
		})
		if err != nil {
			return 0, err
		}

		for _, c := range page {
			item, err := v.threadItem(c.h)
			if err != nil {
				return 0, err
			}
			if item.kind != EntryMessage || c.referenced && !matches(item.text.f.Text) {
				continue
			}
			if visit != nil {
				if err := visit(item); errors.Is(err, errNotWanted) {
					continue
				} else if err != nil {
					return 0, err
				}
			}
			n++
			if n == limit {
				return n, nil
			}
		}
		if scanned < batch {
			break
		}

		batch = max(batch, walkBatch)
	}
	return n, nil
}

func historyLimit(limit int) (int, error) {
	switch {
	case limit < 0:
		return 0, userErr("limit must not be negative")
	case limit == 0:
		return DefaultHistory, nil
	case limit > MaxHistory:
		return MaxHistory, nil
	}
	return limit, nil
}

func placeOf(v *roomView, room, before, what string) (store.Held, error) {
	_, id := cutNotice(before)
	h, ok, err := v.rd.Record(room, id)
	if err != nil {
		return store.Held{}, err
	}
	if !ok || h.Record.Fields().Kind != core.KindMessage {
		return store.Held{}, codedErr(ErrorNotFound, "message %q is not in %s here", before, what)
	}
	return h, nil
}
