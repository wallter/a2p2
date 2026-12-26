// One look of a read at the rooms: their entries, labelled, cut to a page.

package node

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

func includesRoom(rooms []string, id string) bool {
	if len(rooms) == 0 {
		return true
	}
	_, ok := slices.BinarySearch(rooms, id)
	return ok
}

func (s *Surface) inbox(ctx context.Context, label, room string, w *inboxWindow) (InboxView, error) {
	rs, err := s.readRooms(ctx, room)
	if err != nil {
		return InboxView{}, err
	}
	selected := rs
	if w != nil && len(w.filter.rooms) > 0 {
		selected = make([]store.LogRoom, 0, len(w.filter.rooms))
		for _, r := range rs {
			if includesRoom(w.filter.rooms, r.ID) {
				selected = append(selected, r)
			}
		}
	}
	out, err := s.rawInbox(ctx, label, selected, w)
	if err != nil {
		return InboxView{}, err
	}
	if w != nil {
		out.More, out.MoreToYou, out.Questions = w.more, w.moreToYou, w.open
	}
	questions := w.questions()
	if len(out.Entries) == 0 && len(questions) == 0 {
		return out, nil
	}
	var nodes []string
	if w == nil {
		nodes = entryNodes(out.Entries)
	} else {
		nodes = slices.Collect(maps.Keys(w.nodes))
	}

	var labels map[string]string
	switch room {
	case "":
		labels = s.shownLabels(rs)
	case s.local:
		labels = map[string]string{room: LocalLabel}
	default:
		return out, s.labelEntries(ctx, nodes, out.Entries, questions)
	}
	return out, s.labelEntriesWith(ctx, labels, nodes, out.Entries, questions)
}

func (s *Surface) rawInbox(ctx context.Context, label string, rs []store.LogRoom, w *inboxWindow) (InboxView, error) {
	out := InboxView{levels: make(map[string]string, len(rs))}
	err := s.eachRoom(ctx, label, rs, out.levels, func(string) *inboxWindow { return w }, func(_ string, v InboxView) {
		out.Entries = w.merge(out.Entries, v.Entries)
		out.Waiting = append(out.Waiting, v.Waiting...)
		out.expiry.merge(v.expiry)
	})
	if err != nil {
		return InboxView{}, err
	}
	sortEntries(out.Entries)
	return out, nil
}

// eachRoom reads what each room holds for the agent through a window of its own.
// It does not visit a room that holds nothing. levels gets the agent's level of all.
func (s *Surface) eachRoom(ctx context.Context, label string, rs []store.LogRoom, levels map[string]string,
	window func(room string) *inboxWindow, visit func(room string, v InboxView)) error {
	if s.scanned != nil {
		defer s.scanned(len(rs), time.Now())
	}
	silent, err := s.m.silentRooms(ctx, label, idsOf(rs))
	if err != nil {
		return err
	}
	for _, r := range rs {
		if level, ok := silent[r.ID]; ok {
			levels[r.ID] = level
			continue
		}
		v, err := s.m.inboxAt(ctx, r.ID, label, window(r.ID), true, levels)
		if errors.Is(err, ErrUnknownAgent) {
			return codedErr(ErrorNotRegistered, "agent %s is not registered; call register first", s.agentID(label, s.m.ID))
		}
		if err != nil {
			return err
		}
		visit(r.ID, v)
	}
	return nil
}

func (s *Surface) pageOf(ctx context.Context, o InboxOpts, v InboxView, limit int) (InboxView, error) {
	if err := s.markShortShared(ctx, v.Entries[:min(limit, len(v.Entries))]); err != nil {
		return InboxView{}, err
	}
	return o.page(v, limit)
}

func withoutRequests(es []Entry) []Entry {
	out := make([]Entry, 0, len(es))
	for _, e := range es {
		if e.Kind != EntryRequest {
			out = append(out, e)
		}
	}
	return out
}
