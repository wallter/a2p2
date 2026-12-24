package node

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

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

func (m *Machine) Seen(ctx context.Context, room, agent string, reads []store.Read) ([]SeenResult, error) {
	res, _, err := m.seen(ctx, room, agent, reads)
	return res, err
}

// seen also says how many posts whose time ended unread the cursors passed.
func (m *Machine) seen(ctx context.Context, room, agent string, reads []store.Read) (results []SeenResult, older int, err error) {
	if err := checkAgent(agent); err != nil {
		return nil, 0, err
	}
	if m.setAside != nil {
		if err := m.setAside(room); err != nil {
			return nil, 0, err
		}
	}
	if err := m.pruneIfDue(ctx); err != nil {
		return nil, 0, err
	}
	now := m.now()
	var expiredByClock bool
	err = m.st.Seen(ctx, agent, room, func(rd *store.Reader) (store.SeenPlan, error) {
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
		reads, shared, err := v.fullVersions(g, reads)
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
			case shared[i] != nil:
				results[i].Reason, results[i].Full = SeenAmbiguous, shared[i]
				continue
			case receipt && listed != "" && listed != r.Version && r.Version == r.Key:
				results[i].Reason = SeenVersionChanged // an edit of it was shown since
				continue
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
		g.lapsed = 0
		pos, _, err := v.walk(g, agent, nil)
		if err != nil {
			return store.SeenPlan{}, err
		}
		older = g.lapsed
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
	return results, older, err
}

func (m *Machine) Showed(ctx context.Context, room, agent string, es []Entry, inbox bool) error {
	_, err := m.showed(ctx, room, agent, es, inbox)
	return err
}

// showed records what a read showed the agent. Of an inbox read it leaves out,
// and returns, the messages that passed says must not be shown.
func (m *Machine) showed(ctx context.Context, room, agent string, es []Entry, inbox bool) (gone map[string]bool, err error) {
	var rows []store.Shown
	var gen int64
	var current func(*store.Reader, []store.Shown) ([]store.Shown, error)
	if inbox {
		current = func(rd *store.Reader, rows []store.Shown) (_ []store.Shown, err error) {
			gone, err = passed(rd, agent, room, es)
			return slices.DeleteFunc(rows, func(r store.Shown) bool { return gone[r.Key] }), err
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

		case e.Kind == EntryMessage && e.Version != "" && (mayHandle(e, m.ID, agent) || len(e.Files) > 0 || e.FilesPending):
			rows = append(rows, store.Shown{Key: store.TextMarkKey(e.ID), Version: e.Version, Msg: e.ID})
		}
	}
	changed, err := m.st.ShowAt(ctx, agent, room, gen, rows, current)
	if changed {

		m.wakes.touchInbox(room, agent)
	}
	return gone, err
}

func howShown(e Entry) int {
	if e.TextCut > 0 {
		return store.ShownCut
	}
	return store.ShownListed
}

type PageInboxView struct {
	Mentions           map[string]int
	Entries, Questions []Entry
	Counts             map[string]int
	Waiting            int
}

// PageMemoLife is how long a look at the page's inbox may be reused when
// nothing says it changed. It covers only what changes with time alone; every
// write and every change held in memory ends a look at once.
const PageMemoLife = 15 * time.Second

// pageMemoRooms is how many looks a PageMemo keeps, one per selected room.
const pageMemoRooms = 4

// PageMemo keeps the last looks at the person's unread mail, so that a poll
// with nothing new does not walk it all again. The zero value is ready. It
// holds the person's mail only, never an agent's, and only of the Surface that
// filled it.
type PageMemo struct {
	mu    sync.Mutex
	looks []pageLook // the oldest first
}

// pageLook is one walk of the person's unread mail, with its entries not yet
// labelled: short-id marks follow the membership held in memory, so they are
// worked out on a copy at every use.
type pageLook struct {
	s      *Surface
	room   string
	built  time.Time
	expiry inboxExpiry

	// version and wake are read before the walk, so that a change made while
	// it runs ends the look. version counts the writes that can change what
	// the person has unread; wake closes at any room's change, also one that
	// is only in memory, such as a room set aside.
	version int64
	wake    <-chan struct{}

	rooms []store.LogRoom
	nodes []string
	view  PageInboxView
}

func (l *pageLook) current(now time.Time) bool {
	select {
	case <-l.wake:
		return false
	default:
	}
	age := now.Sub(l.built)
	return age >= 0 && age < PageMemoLife && l.expiry.stable(now) &&
		l.version == l.s.m.st.InboxVersion(HumanLabel)
}

func (s *Surface) walkPage(ctx context.Context, room string) (pageLook, error) {
	l := pageLook{s: s, room: room, built: s.m.now(),
		version: s.m.st.InboxVersion(HumanLabel), wake: s.m.wakes.wait(everyRoom)}
	var err error
	if l.rooms, err = s.readRooms(ctx, ""); err != nil {
		return pageLook{}, err
	}
	w := newInboxWindow(inboxFilter{}, MaxInboxLimit)
	p := &pageWindow{self: s.m.ID, room: room, forPerson: s.forPerson, counts: make(map[string]int)}
	w.page = p
	v, err := s.rawInbox(ctx, HumanLabel, l.rooms, w)
	if err != nil {
		return pageLook{}, err
	}
	sortEntries(p.questions)
	l.expiry = v.expiry
	l.nodes = slices.Collect(maps.Keys(w.nodes))
	l.view = PageInboxView{Entries: v.Entries, Questions: p.questions, Mentions: p.mentions, Counts: p.counts, Waiting: len(v.Waiting)}
	return l, nil
}

// render labels a copy of the look for one caller.
func (l *pageLook) render(ctx context.Context) (PageInboxView, error) {
	out := l.view
	out.Entries, out.Questions = slices.Clone(out.Entries), slices.Clone(out.Questions)
	out.Counts, out.Mentions = maps.Clone(out.Counts), maps.Clone(out.Mentions)
	if len(out.Entries) == 0 && len(out.Questions) == 0 {
		return out, nil
	}
	err := l.s.labelEntriesWith(ctx, l.s.shownLabels(l.rooms), l.nodes, out.Entries, out.Questions)
	return out, err
}

// PageInbox is what the person has unread: the entries of the selected room,
// the questions of every room, and a count per room.
func (s *Surface) PageInbox(ctx context.Context, room string) (PageInboxView, error) {
	return s.LookAtPage(ctx, nil, room)
}

// LookAtPage is PageInbox that reuses memo's look at the same room while it is
// current. A nil memo always walks.
func (s *Surface) LookAtPage(ctx context.Context, memo *PageMemo, room string) (PageInboxView, error) {
	if room == "" {
		room = s.local
	}
	if memo == nil {
		l, err := s.walkPage(ctx, room)
		if err != nil {
			return PageInboxView{}, err
		}
		return l.render(ctx)
	}
	// Held during a walk: two looks at once cost one walk.
	memo.mu.Lock()
	defer memo.mu.Unlock()
	now := s.m.now()
	memo.looks = slices.DeleteFunc(memo.looks, func(l pageLook) bool { return l.s != s || !l.current(now) })
	if i := slices.IndexFunc(memo.looks, func(l pageLook) bool { return l.room == room }); i >= 0 {
		return memo.looks[i].render(ctx)
	}
	l, err := s.walkPage(ctx, room)
	if err != nil {
		return PageInboxView{}, err
	}
	// A look whose text has already passed its time is not kept.
	if l.expiry.stable(now) {
		if len(memo.looks) >= pageMemoRooms {
			memo.looks = slices.Delete(memo.looks, 0, 1)
		}
		memo.looks = append(memo.looks, l)
	}
	return l.render(ctx)
}
