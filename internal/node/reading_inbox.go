package node

import (
	"context"
	"errors"
	"slices"

	"github.com/wallter/a2p2/internal/store"
)

func (m *Machine) Inbox(ctx context.Context, room, agent string) (InboxView, error) {
	return m.inboxAt(ctx, room, agent, nil, false, make(map[string]string))
}

func (v *roomView) inboxAgent(agent, level string, load func(*roomView) error) (*agentState, error) {
	if level == "" {
		if err := checkAgent(agent); err != nil {
			return nil, err
		}
		silent, err := v.mail.silentRooms(v.rd, agent, v.self, []string{v.room})
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrUnknownAgent
		}
		if err != nil {
			return nil, err
		}
		if current, ok := silent[v.room]; ok {
			return &agentState{level: current}, nil
		}
	} else if err := v.requireAgent(agent); err != nil {
		return nil, err
	}
	if err := load(v); err != nil {
		return nil, err
	}
	if err := v.loadStreams(); err != nil {
		return nil, err
	}
	return v.loadAgent(agent, level != "")
}

func (m *Machine) inboxAt(ctx context.Context, room, agent string, w *inboxWindow, withRequests bool, levels map[string]string) (InboxView, error) {
	var out InboxView
	err := m.readView(ctx, room, func(v *roomView) error {
		g, err := v.inboxAgent(agent, "", (*roomView).loadForEntries)
		if err != nil {
			return err
		}
		es, ws, err := v.listing(g, agent, w)

		if err == nil && withRequests && (w == nil || !w.filter.active()) {
			var ok bool
			var failed error
			err = v.requestEntries(agent, func(e Entry) {
				e.ToYou = true
				if ok, failed = w.takes(v, g, agent, e); ok {
					es = w.add(es, e)
				}
			})
			err = errors.Join(err, failed)
			es = w.trim(es)
		}
		levels[room] = g.level
		out = InboxView{Entries: es, Waiting: ws, expiry: v.expiry, levels: levels}
		return err
	})
	return out, err
}

func (m *Machine) Showed(ctx context.Context, room, agent string, es []Entry, inbox bool) error {
	_, err := m.showed(ctx, room, agent, es, inbox)
	return err
}

// showed records what a read showed the agent. Of an inbox read it leaves out,
// and returns, the messages that passed says must not be shown. In any other
// view it marks the entries that complete a cut one.
func (m *Machine) showed(ctx context.Context, room, agent string, es []Entry, inbox bool) (gone map[string]bool, err error) {
	var rows []store.Shown
	var gen int64
	var current func(*store.Reader, []store.Shown) ([]store.Shown, error)
	if inbox {
		current = func(rd *store.Reader, rows []store.Shown) (_ []store.Shown, err error) {
			gone, err = passed(rd, agent, room, es)
			return slices.DeleteFunc(rows, func(r store.Shown) bool { return gone[r.Key] }), err
		}
	} else {
		current = func(rd *store.Reader, rows []store.Shown) ([]store.Shown, error) {
			cut, err := rd.CutShown(agent, room)
			return append(rows, cutTexts(cut).complete(es)...), err
		}
	}
	for _, e := range es {
		if e.gen != 0 {
			if gen != 0 && gen != e.gen {
				return nil, nil
			}
			gen = e.gen
		}
		switch {
		case inbox:
			rows = append(rows, store.Shown{Key: e.Key, Version: e.Version, Msg: e.ID, How: howShown(e)})
			if listed(e) { // a thread view may have shown it without the list
				rows = append(rows, textMark(e))
			}

		case e.Kind == EntryMessage && e.Version != "" && (mailFor(e, m.ID, agent) || listed(e) || e.FilesPending):
			rows = append(rows, textMark(e))
		}
	}
	changed, err := m.st.ShowAt(ctx, agent, room, gen, rows, current)
	if changed {

		m.wakes.touchInbox(room, agent)
	}
	return gone, err
}

// listed reports whether the entry says what its files are, or that they will
// not be known.
func listed(e Entry) bool { return len(e.Files) > 0 || e.FilesNote != "" }

// textMark is the receipt of a view that is no inbox read.
func textMark(e Entry) store.Shown {
	m := store.Shown{Key: store.TextMarkKey(e.ID), Version: e.Version, Msg: e.ID}
	if e.FilesPending {
		m.How = store.ShownNoList
	}
	return m
}

func howShown(e Entry) int {
	switch {
	case e.FilesPending: // before a cut: nothing then stands for the whole of it
		return store.ShownNoList
	case e.TextCut > 0:
		return store.ShownCut
	}
	return store.ShownListed
}
