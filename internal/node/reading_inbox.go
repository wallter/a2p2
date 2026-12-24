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

// LookAtPage is what the person has unread: the entries of the selected room,
// the questions of every room, and a count per room. It reuses memo's look at
// the same room while it is current; a nil memo always walks.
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
