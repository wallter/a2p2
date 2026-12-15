package node

// Threads and history: one message's thread, and a room's earlier messages.

import (
	"context"
	"slices"
	"strings"
	"time"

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
	switch {
	case thread == "" && (after != "" || opts.MinEntryBytes != nil):
		es, err = s.m.threadPage(ctx, room, id, after, opts)
	case thread == "":
		es, err = s.m.Thread(ctx, room, id)
	default:
		es, err = s.m.Branch(ctx, room, id)
		if err == nil && after != "" {
			i := slices.IndexFunc(es, func(e Entry) bool { return e.ID == after })
			if i < 0 {
				return nil, threadAnchorError(after)
			}
			es = es[i+1:]
		}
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
	limit, err := historyLimit(limit)
	if err != nil {
		return nil, err
	}
	if room != "" {
		return s.history(ctx, agent, room, limit, histRead{before: before, match: match, mark: true})
	}
	if before != "" {
		return nil, userErr("--before names a message of one room: give --room with it")
	}
	rs, err := s.rooms(ctx)
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, r := range rs {
		es, err := s.history(ctx, agent, r.ID, limit, histRead{match: match})
		if err != nil {
			return nil, err
		}
		out = append(out, es...)
	}
	sortEntries(out)
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	// Only what this page shows is marked shown: an entry of another
	// room that the limit left out must not let the agent fetch its files.
	if agent != "" {
		label, err := s.label(agent)
		if err != nil {
			return nil, err
		}
		if err := s.showed(ctx, label, out, false); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// histRead says which part of a room's history is read: before a message
// (before, an id) or up to a time (upTo, inclusive), only entries whose text
// holds match (a case-insensitive substring; "" keeps all), and with mark,
// what is returned is marked shown to the agent.
type histRead struct {
	before string
	upTo   time.Time
	match  string
	mark   bool
}

// history is the read behind History and Search, as r says.
func (s *Surface) history(ctx context.Context, agent, room string, limit int, r histRead) ([]Entry, error) {
	before, match, mark := r.before, r.match, r.mark
	id, err := s.ResolveRoom(ctx, room)
	if err != nil {
		return nil, err
	}
	label := ""
	if agent != "" {
		if label, err = s.label(agent); err != nil {
			return nil, err
		}
	}
	if limit, err = historyLimit(limit); err != nil {
		return nil, err
	}
	if err := s.resolveIDs(ctx, &before); err != nil {
		return nil, err
	}
	want := strings.ToLower(match)
	var out []Entry
	err = s.m.view(ctx, id, func(v *roomView) error {
		var g *agentState
		if label != "" {
			if err := v.requireAgent(label); err != nil {
				return s.notRegistered(label, err)
			}
			if g, err = v.agent(label); err != nil {
				return err
			}
		}
		var at store.Place
		if before != "" {
			h, err := placeOf(v, id, before, "the room's history")
			if err != nil {
				return err
			}
			at = store.PlaceOf(h.Record)
		} else if !r.upTo.IsZero() {
			// places are compared by time first, in milliseconds: one
			// millisecond on holds everything of upTo's
			at = store.Place{Created: r.upTo.Truncate(time.Millisecond).Add(time.Millisecond)}
		}
		for len(out) < limit {
			hs, err := v.rd.MessagesBefore(id, at, limit)
			if err != nil {
				return err
			}
			for _, h := range hs {
				at = store.PlaceOf(h.Record)
				x := v.keep(h)
				if v.hidden(x.author) {
					continue
				}
				e, err := v.threadEntry(x)
				if err != nil {
					return err
				}
				if e == nil || e.Kind != EntryMessage || len(out) == limit {
					continue
				}
				if want != "" && !strings.Contains(strings.ToLower(e.Text), want) {
					continue
				}
				if g != nil {
					if e.Skipped, err = v.skippedFor(g, label, x); err != nil {
						return err
					}
				}
				out = append(out, *e)
			}
			if len(hs) < limit {
				break
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Reverse(out)
	if label != "" && mark {
		if err := s.showed(ctx, label, out, false); err != nil {
			return nil, err
		}
	}
	return s.withLabels(ctx, out, nil)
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
