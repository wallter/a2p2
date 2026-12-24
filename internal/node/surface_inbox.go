// Reading unread mail: an inbox read, and the one loop that waits for mail.

package node

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// inboxRead is one checked request to read an agent's unread mail.
type inboxRead struct {
	label, room string
	limit       int
	filter      inboxFilter
	InboxOpts
}

func (s *Surface) inboxRead(ctx context.Context, agent, room string, o InboxOpts) (r inboxRead, err error) {
	r = inboxRead{room: room, limit: min(o.Limit, MaxInboxLimit)}
	if r.label, err = s.label(agent); err != nil {
		return r, err
	}
	if o.Rooms, err = s.selectedRooms(ctx, room, o.Rooms); err != nil {
		return r, err
	}
	if room != "" {
		if r.room, err = s.ResolveRoom(ctx, room); err != nil {
			return r, err
		}
	}
	switch {
	case o.Limit < 0:
		return r, userErr("limit must not be negative")
	case o.Limit == 0:
		r.limit = DefaultInboxLimit
	}
	if o.Wait < 0 || o.Wait > MaxWait {
		return r, userErr("wait is 0 to 120 seconds")
	}
	if err := o.check(); err != nil {
		return r, err
	}
	r.InboxOpts = o
	r.filter, err = s.filter(ctx, o, r.room)
	return r, err
}

func (s *Surface) selectedRooms(ctx context.Context, room string, rooms []string) ([]string, error) {
	if len(rooms) == 0 {
		return nil, nil
	}
	if room != "" {
		return nil, userErr("give room or rooms, not both")
	}
	ids, err := inboxRoomNames(rooms)
	if err != nil {
		return nil, err
	}
	rs, err := s.readRooms(ctx, "")
	if err != nil {
		return nil, err
	}
	shown := s.shownLabels(rs)
	for i, name := range ids {
		if ids[i], err = s.resolveRoomIn(name, rs, shown); err != nil {
			return nil, err
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

// Inbox is a page of the agent's unread mail. With a wait, a read that finds
// none returns once mail comes that wakes the agent (roomView.wakes).
func (s *Surface) Inbox(ctx context.Context, agent, room string, o InboxOpts) (out InboxView, err error) {
	r, err := s.inboxRead(ctx, agent, room, o)
	if err != nil {
		return InboxView{}, err
	}
	if r.Wait > 0 {
		var end func(bool, error) error
		if ctx, end, err = s.listen(ctx, r, ListenInbox, waitScope{}); err != nil {
			return InboxView{}, err
		}
		defer func() { err = end(len(out.Entries) > 0, err) }()
	}
	deadline := time.Now().Add(r.Wait)
	for {
		look := func(first bool) (*inboxWindow, InboxView, error) {
			w := newInboxWindow(r.filter, r.limit)
			w.look = &waitLook{}
			v, err := s.inbox(ctx, r.label, r.room, w)
			w.look.wakes = w.look.wakes || first && len(v.Entries) > 0
			return w, v, err
		}
		w, v, err := s.await(ctx, r, 0, look)
		if err == nil {
			v, err = s.showPage(ctx, r, v)
		}
		if err != nil {
			return InboxView{}, err
		}
		if v.allGone {
			r.Wait = max(0, time.Until(deadline))
			continue
		}
		if r.Older && r.Wait == 0 && !r.filter.active() {
			v.Older = s.m.passLapsed(ctx, r.label, w.lapsed)
		}
		if len(v.Entries) == 0 && !r.filter.active() {
			v.Earlier, v.EarlierRooms = s.earlierMessages(ctx, agent, room, r.Rooms...)
			v.LeftOut = s.leftOut(ctx, r, v.levels)
		}
		return v, nil
	}
}

// showPage cuts a look to its page and records that the agent was shown it,
// but for what was settled meanwhile: allGone says that nothing else was left.
func (s *Surface) showPage(ctx context.Context, r inboxRead, v InboxView) (InboxView, error) {
	v, err := s.pageOf(ctx, r.InboxOpts, v, r.limit)
	if err != nil || len(v.Entries) == 0 {
		return v, err
	}
	gone, err := s.showed(ctx, r.label, withoutRequests(v.Entries), true)
	if len(gone) > 0 {
		v.Entries = withoutKeys(v.Entries, gone)
		v.allGone = len(v.Entries) == 0
	}
	return v, err
}

// settleCap bounds how long mail that keeps coming holds back an answer, in
// settle times.
const settleCap = 5

// LongestSettle is how long after its wait time a call can still answer.
func LongestSettle(settle time.Duration, signal bool) time.Duration {
	if signal {
		settle *= signalledSettle
	}
	return settleCap * settle
}

// await repeats a look after every change until it found something that wakes
// the reader and nothing more came for the settle time, or the wait is over.
// Then it returns the last look.
func (s *Surface) await(ctx context.Context, r inboxRead, settle time.Duration, look func(first bool) (*inboxWindow, InboxView, error)) (*inboxWindow, InboxView, error) {
	deadline := time.Now().Add(r.Wait)
	hold := listHold{holds: &s.lists, deadline: deadline}
	var burst []store.Read
	var began, changed time.Time
	for first := true; ; first = false {
		if r.Wait == 0 {
			return look(first)
		}
		x := s.m.wakes.waitInbox(r.label, r.room, r.Rooms...)
		before := s.m.st.InboxVersion(r.label)
		w, v, err := look(first)
		if err != nil {
			s.m.wakes.doneInbox(x)
			return w, v, err
		}
		until := deadline
		if w.look.wakes {
			now := time.Now()
			if began.IsZero() {
				began = now
			}
			if changed.IsZero() || !slices.Equal(burst, w.look.fresh) {
				burst, changed = w.look.fresh, now
			}
			quiet := settle
			if w.look.again {
				quiet *= signalledSettle
			}
			until = minTime(changed.Add(quiet), began.Add(LongestSettle(settle, w.look.again)))
			if !r.Listen.Until.IsZero() {
				until = minTime(until, r.Listen.Until)
			}
			if !now.Before(until) {
				again, err := hold.wait(ctx, s.pendingLists(r, v), x.ch)
				s.m.wakes.doneInbox(x)
				if again && err == nil {
					continue
				}
				return w, v, err
			}
		} else {
			began, changed = time.Time{}, time.Time{} // read elsewhere meanwhile
		}
		s.m.wakes.setLevels(x, v.levels)
		if s.waiting != nil {
			s.waiting()
		}
		again := waitUntil(ctx, x.ch, until, func() bool {
			return before == s.m.st.InboxVersion(r.label) && v.expiry.stable(s.m.now())
		})
		ended := time.Now()
		s.m.wakes.doneInbox(x)
		switch {
		case ctx.Err() != nil:
			return w, v, ctx.Err()
		case !again && began.IsZero():
			return w, v, nil
		case again && s.fallback != nil:
			select {
			case <-x.ch:
			default:
				s.fallback(r.label, ended)
			}
		}
	}
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// scope says what a waiting read covers, for the lists of open waits and to
// tell two waits for the same mail.
func (r inboxRead) scope() waitScope {
	out := waitScope{kind: waitUnfiltered, rooms: r.Rooms}
	if r.room != "" {
		out.rooms = []string{r.room}
	}
	if r.filter.active() {
		out.kind = waitFiltered
		out.filter = strings.Join(r.From, "\x00") + "\x01" + strings.Join(r.First, "\x00")
	}
	return out
}
