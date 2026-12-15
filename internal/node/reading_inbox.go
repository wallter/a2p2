package node

// Inbox and Seen: what an agent has not confirmed, what a read showed,
// and the peeks over the same inbox.

import (
	"context"

	"github.com/wallter/a2p2/internal/store"
)

// Inbox shows agent what it has not confirmed in room, in each author's
// order, and what the walk waits for. It marks nothing [R7].
func (m *Machine) Inbox(ctx context.Context, room, agent string) (InboxView, error) {
	return m.inboxAt(ctx, room, agent, "", nil, false)
}

// inboxAt is Inbox as it will be once agent's level in room is level, by
// SetLevel's rule, with nothing written: a read that also sets a level
// checks its budget against it before the level is set (D70). "" is the
// level as it is.
func (m *Machine) inboxAt(ctx context.Context, room, agent, level string, w *inboxWindow, withRequests bool) (InboxView, error) {
	var out InboxView
	err := m.view(ctx, room, func(v *roomView) error {
		if err := v.requireAgent(agent); err != nil {
			return err
		}
		g, err := v.agent(agent)
		if err != nil {
			return err
		}
		if level != "" && level != g.level {
			skip := make(map[string]bool, len(g.skip))
			for id := range g.skip {
				skip[id] = true
			}
			if err := v.forAgent(g, agent, func(r *rec) error {
				if !g.listed(r) && !admits(g.level, r) && admits(level, r) {
					skip[r.id] = true
				}
				return nil
			}); err != nil {
				return err
			}
			g.level, g.skip = level, skip
		}
		es, ws, err := v.listing(g, agent, w)
		// Only the surface can confirm file decisions. A filtered page
		// contains only messages, so it cannot include these notices.
		if err == nil && withRequests && (w == nil || !w.filter.active()) {
			err = v.requestEntries(agent, func(e Entry) { es = w.add(es, e) })
			es = w.trim(es)
		}
		out = InboxView{Entries: es, Waiting: ws, expiry: v.expiry, levels: map[string]string{room: g.level}}
		return err
	})
	return out, err
}

// Seen confirms entries for agent [R7]. A confirmation counts only if a
// full inbox listing showed the agent that key at that version (a receipt,
// Showed) and its key and version are exactly an entry Inbox would show
// the agent now, worked out in the same transaction (a listed message is
// never kept out by a level changed since); the others are refused one by one,
// with a reason, and the rest applied. Then the agent's cursors move past
// everything confirmed or not meant for it. Seen is the only thing that
// marks anything seen.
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
		// Retain only requested items. Their versions must still match
		// both the receipt and the current inbox in this transaction.
		byKey := make(map[string]inboxItem, len(reads))
		for _, r := range reads {
			byKey[r.Key] = inboxItem{}
		}
		_, _, err = v.walk(g, agent, func(i inboxItem) error {
			if _, want := byKey[i.key]; want {
				byKey[i.key] = i
			}
			return nil
		})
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
				v.addHead(g.heads, h)
				touched[h.author] = true
			}
		}
		pos, _, err := v.walk(g, agent, nil)
		if err != nil {
			return store.SeenPlan{}, err
		}
		p.Heads = map[string][]string{}
		for a := range touched {
			p.Heads[a] = g.heads[a]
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

// Showed records what a read returned to agent in room, in one
// transaction (store/shown.go). For a full inbox listing (inbox true) it
// keeps a receipt of every entry, key and version, which Seen requires.
// For a thread, branch, recent or skipped view it marks the messages whose
// text was shown and that the agent may report handled. Either lets the
// agent report a message whose text it was shown handled. It moves no
// cursor and marks nothing seen.
//
// Its transaction comes after the read's: rows are written only while
// room is at the generation the read saw, so a read made before a leave
// and a rejoin leaves no receipt in the room joined again (F70).
func (m *Machine) Showed(ctx context.Context, room, agent string, es []Entry, inbox bool) error {
	var rows []store.Shown
	var gen int64
	for _, e := range es {
		if e.gen != 0 {
			if gen != 0 && gen != e.gen {
				return nil // read across a leave and a rejoin: no receipts
			}
			gen = e.gen
		}
		switch {
		case inbox:
			rows = append(rows, store.Shown{Key: e.Key, Version: e.Version, Msg: e.ID})
		// A message with files is marked too, so that the agent may fetch
		// what it was shown (Files.Fetch asks for the version); reporting
		// it handled still needs mayHandle (Handled checks CanHandle first).
		case e.Kind == EntryMessage && e.Version != "" && (mayHandle(e, m.ID, agent) || len(e.Files) > 0 || e.FilesPending):
			rows = append(rows, store.Shown{Key: store.TextMarkKey(e.ID), Version: e.Version, Msg: e.ID})
		}
	}
	changed, err := m.st.ShowAt(ctx, agent, room, gen, rows)
	if changed {
		// A receipt lets its message through the agent's level (keptOut):
		// another session of agent waiting in room looks again now.
		m.wakes.touchInbox(room, agent)
	}
	return err
}

// PageInboxView keeps the sidebar totals and selected room's page on
// the same snapshot. Questions and replies are global and uncapped.
type PageInboxView struct {
	Entries, Questions []Entry
	Counts             map[string]int
	Waiting            int
}

// PageInbox reads all rooms once. An empty room selects the local room.
// Only Listed, called for entries the page drew, keeps a receipt.
func (s *Surface) PageInbox(ctx context.Context, room string) (PageInboxView, error) {
	if room == "" {
		room = s.local
	}
	v, err := s.rawInbox(ctx, HumanLabel, "", "", nil)
	if err != nil {
		return PageInboxView{}, err
	}
	// Resolve ambiguous author and recipient IDs once across all lists,
	// including mail beyond the page. Only ordinary mail uses the cap.
	v.Entries, err = s.listed(ctx, v.Entries, nil)
	if err != nil {
		return PageInboxView{}, err
	}
	page := PageInboxView{Entries: v.Entries[:0], Counts: make(map[string]int), Waiting: len(v.Waiting)}
	for _, e := range v.Entries {
		if s.forPerson(e) {
			page.Questions = append(page.Questions, e)
			continue
		}
		page.Counts[e.Room]++
		if e.Room == room && len(page.Entries) < MaxInboxLimit {
			page.Entries = append(page.Entries, e)
		}
	}
	clear(v.Entries[len(page.Entries):])
	return page, nil
}
