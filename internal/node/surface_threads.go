package node

// Threads and history: one message's thread, and a room's earlier messages.

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// Thread shows the thread of message id (the whole thread when id starts
// one, else the branch under it). It marks nothing seen; the agent may then
// report a message whose text it showed handled (Machine.Showed).
//
// With after set, it leaves out what was read before: only the entries
// that follow message after in the thread's order, so re-reading a thread
// does not repeat it.
func (s *Surface) Thread(ctx context.Context, agent, id, after string) ([]Entry, error) {
	label, err := s.label(agent)
	if err != nil {
		return nil, err
	}
	es, err := s.threadAfter(ctx, ViewOpts{Thread: id, After: after})
	if err == nil {
		err = s.showed(ctx, label, es, false)
	}
	return es, err
}

func threadAnchorError(after string) error {
	return codedErr(ErrorNotFound, "message %s is not in this thread here: give the id of a message the thread view showed", after)
}

func (s *Surface) threadAfter(ctx context.Context, opts ViewOpts) ([]Entry, error) {
	id, after := opts.Thread, opts.After
	if err := s.resolveIDs(ctx, &id, &after); err != nil {
		return nil, err
	}
	_, after = cutNotice(after)
	_, id = cutNotice(id) // a notice's key names its message
	room, err := s.roomOf(ctx, id)
	if err != nil {
		return nil, err
	}
	var thread string
	err = s.m.st.View(ctx, func(rd *store.Reader) error {
		h, ok, err := rd.Record(room, id)
		if err == nil && !ok {
			err = ErrNotHeld // pruned since roomOf found it
		}
		if err == nil {
			thread = h.Record.Fields().Thread
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	var es []Entry
	if thread == "" && after == "" && opts.MinEntryBytes == nil {
		es, err = s.m.Thread(ctx, room, id)
	} else {
		es, err = s.m.threadPage(ctx, room, id, after, thread != "", opts)
	}
	return s.withLabels(ctx, es, err)
}

// History is the room's messages held here with their text, oldest first:
// at most limit, before message before if given. Pages run by place
// (created, author, seq, id; sortEntries) through an index; before may
// name a message withdrawn or expired since, since its header stays. Text
// this machine may not read is not held, so it is never shown. It marks
// nothing seen. With agent, it marks the entries the agent's level kept
// out of its inbox (Skipped), and the agent may then report a message
// whose text it showed handled (Machine.Showed).
func (s *Surface) History(ctx context.Context, agent, room, before string, limit int) ([]Entry, error) {
	return s.history(ctx, agent, room, limit, histRead{before: before, mark: true})
}

// Search is History's read filtered to the messages whose text holds
// match, a case-insensitive substring of the text shown (the newest
// version's): the newest limit of them, oldest first as History prints.
// In every room when room is empty, and then before pages one room only,
// which is asked with --room. Nothing is marked seen.
func (s *Surface) Search(ctx context.Context, agent, room, match, before string, limit int) ([]Entry, error) {
	return s.history(ctx, agent, room, limit, histRead{before: before, match: match, all: room == "", mark: true})
}

// histRead selects a page and whether to mark it shown. Only unscoped
// search spans rooms. History without a room reads the local room.
// ViewPage defers marking until its byte budget selects the final entries.
type histRead struct {
	before string
	match  string
	all    bool
	mark   bool
	window viewWindow
}

func (s *Surface) history(ctx context.Context, agent, room string, limit int, r histRead) ([]Entry, error) {
	limit, err := historyLimit(limit)
	if err != nil {
		return nil, err
	}
	var rs []store.LogRoom
	if !r.all {
		// An empty selector would ask rooms for every room. Only
		// unscoped search spans rooms. Plain history defaults to local.
		if room == "" {
			room = LocalLabel
		}
		if rs, err = s.rooms(ctx, room); err != nil {
			return nil, err
		}
	} else if r.before != "" {
		return nil, userErr("--before names a message of one room: give --room with it")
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
		// A search without hits never needs display labels.
		if rs, err = s.readRooms(ctx, ""); err != nil {
			return nil, err
		}
	}
	r.match = strings.ToLower(r.match)
	nodes := map[string]bool{}
	var out []Entry
	for _, room := range rs {
		es, err := s.roomHistory(ctx, label, room.ID, limit, r, nodes)
		if err != nil {
			return nil, err
		}
		// A later room can only displace entries from the newest page.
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
	// Only mark the final page. A match in another room that the limit
	// left out must not let the agent fetch its files.
	if label != "" && r.mark {
		if err := s.showed(ctx, label, out, false); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// newestHistory merges two oldest-first pages from the newest end.
// Equal timestamps still follow author, sequence and record ID.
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

// roomHistory uses an already resolved room and agent.
func (s *Surface) roomHistory(ctx context.Context, label, id string, limit int, r histRead, nodes map[string]bool) ([]Entry, error) {
	var out []Entry
	err := s.m.view(ctx, id, func(v *roomView) error {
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
		var at store.Place
		if r.before != "" {
			h, err := placeOf(v, id, r.before, "the room's history")
			if err != nil {
				return err
			}
			at = store.PlaceOf(h.Record)
		}
		full := false
		_, err := v.walkHistory(at, limit, r.match, func(item inboxItem) error {
			e, err := v.header(item)
			if err != nil {
				return err
			}
			// Even an omitted correspondent can make a displayed ID
			// ambiguous. Only candidates need file and parent lookups.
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

// walkHistory visits visible messages newest first. A nil visit counts
// the same messages without rendering them for the new-label hint.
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
		err := v.rd.ReadHistory(v.room, at, batch, func(h store.ReadRecord, referenced bool) {
			scanned++
			at = store.Place{Created: h.Fields.Created, Author: h.Author, Seq: h.Fields.Seq, ID: h.ID}
			// Without a reference, no edit can turn a miss into a hit.
			// Advance past it without keeping the record in the room view.
			if v.hidden(h.Author) || !referenced && !matches(h.Fields.Text) {
				return
			}
			page = append(page, candidate{v.cacheMessage(h, referenced), referenced})
		})
		if err != nil {
			return 0, err
		}
		// Close the batch cursor before querying edits and parent previews.
		for _, c := range page {
			item, err := v.threadItem(c.h)
			if err != nil {
				return 0, err
			}
			if item.kind != EntryMessage || c.referenced && !matches(item.text.f.Text) {
				continue
			}
			if visit != nil {
				if err := visit(item); err != nil {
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
		// Keep the first read small for a recent hit. A sparse search
		// with limit one should not need one query per older message.
		batch = max(batch, walkBatch)
	}
	return n, nil
}

// historyLimit checks a page size: 0 is DefaultHistory, and at most
// MaxHistory.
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

// placeOf is the message a page's before names, held in room.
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
