package node

import (
	"context"
	"errors"

	"github.com/wallter/a2p2/internal/store"
)

func (m *Machine) Inbox(ctx context.Context, room, agent string) (InboxView, error) {
	return m.inboxAt(ctx, room, agent, "", nil, false, make(map[string]string))
}

func (v *roomView) inboxAgent(agent, level string, load func(*roomView) error) (*agentState, error) {
	if level == "" {
		if err := checkAgent(agent); err != nil {
			return nil, err
		}
		current, err := v.rd.CaughtUpLevel(agent, v.room, v.self)
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrUnknownAgent
		}
		if err != nil {
			return nil, err
		}
		if current != "" {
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

func (m *Machine) inboxAt(ctx context.Context, room, agent, level string, w *inboxWindow, withRequests bool, levels map[string]string) (InboxView, error) {
	var out InboxView
	err := m.readView(ctx, room, func(v *roomView) error {
		g, err := v.inboxAgent(agent, level, (*roomView).loadForEntries)
		if err != nil {
			return err
		}
		if level != "" && level != g.level {
			skip := make(map[string]bool, len(g.skip))
			for id := range g.skip {
				skip[id] = true
			}
			if err := v.newlyAdmitted(g, agent, level, func(id string) {
				skip[id] = true
			}); err != nil {
				return err
			}
			g.level, g.skip = level, skip
		}
		es, ws, err := v.listing(g, agent, w)

		if err == nil && withRequests && (w == nil || !w.filter.active()) {
			err = v.requestEntries(agent, func(e Entry) { es = w.add(es, e) })
			es = w.trim(es)
		}
		levels[room] = g.level
		out = InboxView{Entries: es, Waiting: ws, expiry: v.expiry, levels: levels}
		return err
	})
	return out, err
}

func (m *Machine) Seen(ctx context.Context, room, agent string, reads []store.Read) ([]SeenResult, error) {
	if err := checkAgent(agent); err != nil {
		return nil, err
	}
	if m.setAside != nil {
		if err := m.setAside(room); err != nil {
			return nil, err
		}
	}
	if err := m.pruneIfDue(ctx); err != nil {
		return nil, err
	}
	now := m.now()
	var results []SeenResult
	var expiredByClock bool
	err := m.st.Seen(ctx, agent, room, func(rd *store.Reader) (store.SeenPlan, error) {
		v := m.newView(rd, room, now)
		defer func() { expiredByClock = v.expiry.clockOnly }()
		if err := v.load(); err != nil {
			return store.SeenPlan{}, err
		}
		if err := v.requireAgent(agent); err != nil {
			return store.SeenPlan{}, err
		}
		g, err := v.agent(agent)
		if err != nil {
			return store.SeenPlan{}, err
		}
		byKey, err := v.confirmationItems(g, agent, reads)
		if err != nil {
			return store.SeenPlan{}, err
		}
		heads, err := rd.ReadHeads(agent, room)
		if err != nil {
			return store.SeenPlan{}, err
		}
		before := copyCursor(g.cursor)
		touched := map[string]bool{}
		var p store.SeenPlan
		results = make([]SeenResult, len(reads))
		for i, r := range reads {
			results[i] = SeenResult{Key: r.Key, Version: r.Version}
			item := byKey[r.Key]
			listed, receipt := g.receipts[r.Key]
			switch {
			case item.h == nil || !receipt || listed != r.Version:
				results[i].Reason = SeenNotShown
				continue
			case item.read().Version != r.Version:
				results[i].Reason = SeenVersionChanged
				continue
			}
			results[i].Confirmed = true
			read := item.read()
			g.confirm(read)
			p.Reads = append(p.Reads, read)
			h, err := v.get(item.h.id)
			if err != nil {
				return store.SeenPlan{}, err
			}
			if h != nil {
				if _, err := v.addHead(heads, h); err != nil {
					return store.SeenPlan{}, err
				}
				touched[h.author] = true
			}
		}
		pos, _, err := v.walk(g, agent, nil)
		if err != nil {
			return store.SeenPlan{}, err
		}
		p.Heads = map[string][]string{}
		for a := range touched {
			p.Heads[a] = heads[a]
		}
		for s, n := range pos {
			if before[s] != n {
				p.Cursors = append(p.Cursors, store.Cursor{Author: s.author, Epoch: s.epoch, Start: g.start[s], Pos: n, Early: g.early[s]})
			}
		}
		return p, nil
	})
	if expiredByClock {
		m.pruneDue.Store(true)
	}
	return results, err
}

var errItemsFound = errors.New("all requested inbox items found")

func (v *roomView) confirmationItems(g *agentState, agent string, reads []store.Read) (map[string]inboxItem, error) {
	byKey := make(map[string]inboxItem, min(len(reads), len(g.receipts)))
	for _, r := range reads {
		if listed, ok := g.receipts[r.Key]; ok && listed == r.Version {
			byKey[r.Key] = inboxItem{}
		}
	}
	left := len(byKey)
	if left == 0 {
		return nil, nil
	}
	_, _, err := v.walk(g, agent, func(item inboxItem) error {
		if prior, want := byKey[item.key]; want && prior.h == nil {
			byKey[item.key] = item
			left--
			if left == 0 {
				return errItemsFound
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, errItemsFound) {
		return nil, err
	}
	return byKey, nil
}

func (m *Machine) Showed(ctx context.Context, room, agent string, es []Entry, inbox bool) error {
	var rows []store.Shown
	var gen int64
	for _, e := range es {
		if e.gen != 0 {
			if gen != 0 && gen != e.gen {
				return nil
			}
			gen = e.gen
		}
		switch {
		case inbox:
			rows = append(rows, store.Shown{Key: e.Key, Version: e.Version, Msg: e.ID})

		case e.Kind == EntryMessage && e.Version != "" && (mayHandle(e, m.ID, agent) || len(e.Files) > 0 || e.FilesPending):
			rows = append(rows, store.Shown{Key: store.TextMarkKey(e.ID), Version: e.Version, Msg: e.ID})
		}
	}
	changed, err := m.st.ShowAt(ctx, agent, room, gen, rows)
	if changed {

		m.wakes.touchInbox(room, agent)
	}
	return err
}

type PageInboxView struct {
	Entries, Questions []Entry
	Counts             map[string]int
	Waiting            int
}

func (s *Surface) PageInbox(ctx context.Context, room string) (PageInboxView, error) {
	if room == "" {
		room = s.local
	}
	w := newInboxWindow(inboxFilter{}, MaxInboxLimit)
	p := &pageWindow{room: room, forPerson: s.forPerson, counts: make(map[string]int)}
	w.page = p
	v, err := s.inbox(ctx, HumanLabel, "", "", w)
	if err != nil {
		return PageInboxView{}, err
	}
	sortEntries(p.questions)
	return PageInboxView{
		Entries: v.Entries, Questions: p.questions, Counts: p.counts, Waiting: len(v.Waiting),
	}, nil
}
