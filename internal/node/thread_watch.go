package node

import (
	"context"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/store"
)

// threadWatch is the part of an inbox wait that ends on a new message in one
// thread or branch. Its baseline, the anchor, is fixed when the watch starts.
type threadWatch struct {
	id, room string
	thread   string
	root     bool
	anchor   *Entry
	head     string

	other     *Entry
	otherSet  bool
	otherHead string
}

func (w *threadWatch) startOther(es []Entry) {
	if w.otherSet {
		return
	}
	w.otherSet, w.otherHead = true, ThreadNone
	for _, e := range es {
		if e.Kind == EntryMessage && (w.other == nil || entryBefore(*w.other, e)) {
			c := e
			w.other, w.otherHead = &c, e.ID
		}
	}
}

func (w *threadWatch) otherArrived(es []Entry) bool {
	for _, e := range es {
		if e.Kind == EntryMessage && (w.other == nil || entryBefore(*w.other, e)) {
			return true
		}
	}
	return false
}

type visibility func(author string) bool

func (s *Surface) visibility(rd *store.Reader, room string) (visibility, error) {
	ms, err := rd.RoomMembers(room)
	if err != nil {
		return nil, err
	}
	if len(ms) == 0 {
		return func(string) bool { return true }, nil
	}
	by := map[string]store.RoomMember{}
	for _, m := range ms {
		by[m.Node] = m
	}
	return func(a string) bool { return a == s.m.ID || by[a].Admitted }, nil
}

// walk visits the ids of the watched messages from the place on, in reading
// order: the thread's, or the branch's as the branch view follows it.
func (s *Surface) walk(rd *store.Reader, w *threadWatch, from store.Place, visit func(id string) (bool, error)) error {
	if w.root {
		return rd.WalkThreadIDs(w.room, w.thread, from, visit)
	}
	return rd.WalkBranchIDs(w.room, w.id, s.m.ID, false, from, visit)
}

// shows reports whether the thread view can list a message the walk visited.
func (w *threadWatch) shows(vis visibility, h store.Held) bool {
	return vis(h.Record.Author()) && (h.Effect != store.EffectBadReference || h.Record.ID() == w.thread)
}

// newest returns the last message the watch shows, or nil. A watch asks once,
// when it starts, because the walk goes through every id.
func (s *Surface) newest(ctx context.Context, w *threadWatch) (*Entry, error) {
	var last *Entry
	err := s.m.st.View(ctx, func(rd *store.Reader) error {
		vis, err := s.visibility(rd, w.room)
		if err != nil {
			return err
		}
		var ids []string
		if err := s.walk(rd, w, store.Place{}, func(id string) (bool, error) {
			ids = append(ids, id)
			return true, nil
		}); err != nil {
			return err
		}
		for _, id := range slices.Backward(ids) {
			h, ok, err := rd.Record(w.room, id)
			if err != nil {
				return err
			}
			if ok && w.shows(vis, h) {
				last = recordEntry(h)
				return nil
			}
		}
		return nil
	})
	return last, err
}

// moved reports whether another agent's message follows the anchor, which
// need not be a message of the branch. It asks the whole thread first: an idle
// watch then ends its look without following the branch, and only what others
// wrote is read.
func (s *Surface) moved(ctx context.Context, w *threadWatch, label string) (bool, error) {
	var from store.Place
	if a := w.anchor; a != nil {
		from = store.Place{Created: a.Created, Author: a.FromNode, Seq: a.Seq, ID: a.Record}
	}
	var found bool
	err := s.m.st.View(ctx, func(rd *store.Reader) error {
		vis, err := s.visibility(rd, w.room)
		if err != nil {
			return err
		}
		look := func(id string) (bool, error) {
			h, ok, err := rd.Record(w.room, id)
			found = err == nil && ok && w.shows(vis, h)
			return !found, err
		}
		if w.root {
			return rd.WalkOthersThreadIDs(w.room, w.thread, from, s.m.ID, label, look)
		}
		others := map[string]bool{}
		err = rd.WalkOthersThreadIDs(w.room, w.thread, from, s.m.ID, label, func(id string) (bool, error) {
			others[id] = true
			return true, nil
		})
		if err != nil || len(others) == 0 {
			return err
		}
		return s.walk(rd, w, from, func(id string) (bool, error) {
			if !others[id] {
				return true, nil
			}
			return look(id)
		})
	})
	return found, err
}

// inScope returns which of the unread entries belong to the watched thread or
// branch. The rest is other mail.
func (s *Surface) inScope(ctx context.Context, w *threadWatch, es []Entry) (map[string]bool, error) {
	out := map[string]bool{}
	unplaced := map[string]bool{}
	for _, e := range es {
		switch {
		case e.Room != w.room:
		case e.ID == w.id || w.root && e.Thread == w.thread:
			out[e.ID] = true
		case e.Thread == w.thread:
			unplaced[e.ID] = true
		}
	}
	if len(unplaced) == 0 {
		return out, nil
	}
	err := s.m.st.View(ctx, func(rd *store.Reader) error {
		return s.walk(rd, w, store.Place{}, func(id string) (bool, error) {
			if unplaced[id] {
				out[id] = true
				delete(unplaced, id)
			}
			return len(unplaced) > 0, nil
		})
	})
	return out, err
}

func (s *Surface) watchThread(ctx context.Context, agent, label string, o InboxOpts, f inboxFilter) (*threadWatch, error) {
	if o.Thread == "" {
		return nil, nil
	}
	if _, err := s.label(agent); err != nil {
		return nil, err
	}
	id := o.Thread
	if err := s.resolveIDs(ctx, &id); err != nil {
		return nil, err
	}
	_, id = cutNotice(id)
	room, err := s.roomOf(ctx, id)
	if err != nil {
		return nil, err
	}
	w := &threadWatch{id: id, room: room, thread: id, root: true}
	err = s.m.st.View(ctx, func(rd *store.Reader) error {
		h, ok, err := rd.Record(room, id)
		if err == nil && !ok {
			err = ErrNotHeld
		}
		if err == nil {
			if t := h.Record.Fields().Thread; t != "" {
				w.thread, w.root = t, false
			}
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	switch {
	case f.after != nil:
		w.anchor = f.after
	case o.ThreadAfter == ThreadNone:
	case o.ThreadAfter != "":
		after := o.ThreadAfter
		if err := s.resolveIDs(ctx, &after); err != nil {
			return nil, err
		}
		if w.anchor, err = s.anchor(ctx, after); err != nil {
			return nil, err
		}
	default:

		if w.anchor, err = s.newest(ctx, w); err != nil {
			return nil, err
		}
	}
	switch o.OtherAfter {
	case "":
	case ThreadNone:
		w.otherSet, w.otherHead = true, ThreadNone
	default:
		after := o.OtherAfter
		if err := s.resolveIDs(ctx, &after); err != nil {
			return nil, err
		}
		if w.other, err = s.anchor(ctx, after); err != nil {
			return nil, err
		}
		w.otherSet, w.otherHead = true, w.other.ID
	}
	if w.anchor != nil {
		w.head = w.anchor.ID
	} else {
		w.head = ThreadNone
	}
	return w, nil
}

// lookAtThread settles one look of a watch. It leaves only other mail in
// v.Entries and sets OtherNew and ThreadNew. When only the thread ends the
// wait it returns the thread view, which has the last word: a reply whose
// text is missing is not in it.
func (s *Surface) lookAtThread(ctx context.Context, agent, label string, w *threadWatch, f inboxFilter, v *InboxView) ([]Entry, error) {
	w.startOther(v.Entries)
	inThread, err := s.inScope(ctx, w, v.Entries)
	if err != nil {
		return nil, err
	}
	if v.ThreadNew, err = s.moved(ctx, w, label); err != nil {
		return nil, err
	}
	v.Entries = f.narrow(v.Entries, inThread)
	v.OtherNew = w.otherArrived(v.Entries)
	if v.OtherNew || !v.ThreadNew {
		return nil, nil
	}
	es, err := s.Thread(ctx, agent, w.id, "")
	if err == nil && !s.viewMoved(es, w, label) {
		v.ThreadNew, es = false, nil
	}
	return es, err
}

func (s *Surface) viewMoved(es []Entry, w *threadWatch, label string) bool {
	for _, e := range es {
		if e.FromNode == s.m.ID && strings.HasPrefix(e.From, label+"@") {
			continue
		}
		if w.anchor == nil || entryBefore(*w.anchor, e) {
			return true
		}
	}
	return false
}

func (s *Surface) threadView(ctx context.Context, agent, label string, w *threadWatch, v *InboxView, es []Entry) error {
	if es == nil {
		var err error
		if es, err = s.Thread(ctx, agent, w.id, ""); err != nil {
			return err
		}
	}
	v.ThreadEntries = es
	v.ThreadNew = s.viewMoved(es, w, label)
	v.ThreadHead = w.head
	v.OtherHead = w.otherHead
	return nil
}
