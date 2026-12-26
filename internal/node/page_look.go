// What the person has unread, as the page shows it.

package node

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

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
