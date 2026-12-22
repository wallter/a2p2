package node

import (
	"context"
	"slices"
	"strings"
	"time"
)

func (s *Surface) Inbox(ctx context.Context, agent, room string, o InboxOpts) (InboxView, error) {
	if len(o.Rooms) > 0 {
		if room != "" {
			return InboxView{}, userErr("give room or rooms, not both")
		}
		ids, err := inboxRoomNames(o.Rooms)
		if err != nil {
			return InboxView{}, err
		}
		rs, err := s.readRooms(ctx, "")
		if err != nil {
			return InboxView{}, err
		}
		shown := s.shownLabels(rs)
		for i, name := range ids {
			ids[i], err = s.resolveRoomIn(name, rs, shown)
			if err != nil {
				return InboxView{}, err
			}
		}
		slices.Sort(ids)
		o.Rooms = slices.Compact(ids)
	}
	v, err := s.inboxRead(ctx, agent, room, o)
	if err == nil && len(v.Entries) == 0 && v.More == 0 && o.After == "" && !o.Mark && len(o.From) == 0 && len(o.First) == 0 && len(o.NotFirst) == 0 && len(o.NotFrom) == 0 && o.Thread == "" {
		v.Earlier, v.EarlierRooms = s.earlierMessages(ctx, agent, room, o.Rooms...)
		v.Filtered = s.filteredLevels(ctx, v.levels)
	}
	return v, err
}

func (s *Surface) inboxRead(ctx context.Context, agent, room string, o InboxOpts) (out InboxView, err error) {
	label, err := s.label(agent)
	if err != nil {
		return InboxView{}, err
	}
	if room != "" {
		if room, err = s.ResolveRoom(ctx, room); err != nil {
			return InboxView{}, err
		}
	}
	if o.Wake && o.Wait > 0 {
		wake, done, refused := s.board.claimWake(ctx, label)
		if refused != nil {
			return InboxView{}, refused
		}
		defer done()
		ctx = wake
		defer func() {
			if err != nil && context.Cause(wake) == errOtherWait {
				out, err = InboxView{}, errOtherWait
			}
		}()
	}
	limit, wait := o.Limit, o.Wait
	switch {
	case limit < 0:
		return InboxView{}, userErr("limit must not be negative")
	case limit == 0:
		limit = DefaultInboxLimit
	case limit > MaxInboxLimit:
		limit = MaxInboxLimit
	}
	if wait < 0 || wait > MaxWait {
		return InboxView{}, userErr("wait is 0 to 120 seconds")
	}
	if err := o.check(); err != nil {
		return InboxView{}, err
	}
	f, err := s.filter(ctx, o, room)
	if err != nil {
		return InboxView{}, err
	}
	mk := ""
	if o.Mark {
		f.mark = true
		f.signalOnly, f.wake = o.SignalOnly, o.Wake
		keyRoom := room
		if len(o.Rooms) > 0 {
			keyRoom = strings.Join(o.Rooms, ",")
		}
		mk = reportedKey(label, keyRoom, f)
	}
	watch, err := s.watchThread(ctx, agent, label, o, f)
	if err != nil {
		return InboxView{}, err
	}
	if wait > 0 {
		ended := s.listen(ctx, label, o)
		defer func() { ended(out, err) }()
	}
	if wait > 0 && !o.Wake {

		var scope waitScope
		if o.Mark {
			scope = waitScope{room, waitUnfiltered}
			if f.selects() {
				scope.kind = waitFiltered
			}
		}
		if o.Mark && len(o.Rooms) > 0 {
			for _, id := range o.Rooms {
				scope.room = id
				defer s.board.openWait(label, scope)()
			}
		} else {
			defer s.board.openWait(label, scope)()
		}
	}
	// Only a plain read says what lapsed, not a wait or a filtered look.
	tell := o.Older && wait == 0 && watch == nil && !o.Snapshot && !f.active()
	start := time.Now()
	deadline := start.Add(wait)
	hold := listHold{holds: &s.lists, deadline: deadline}
	page := func(v InboxView) (InboxView, error) { return s.pageOf(ctx, o, v, limit) }
	groupUntil := start.Add(min(wait, o.Group))
	group := o.SignalOnly && o.Group > 0
	watchGroup := group && wait > 0
	var confirmed <-chan struct{}
	var stop func()
	if watchGroup {
		defer func() {
			if stop != nil {
				stop()
			}
		}()
	}
	for {
		if watchGroup && stop == nil && time.Now().Before(groupUntil) {
			confirmed, stop = s.reported.watchConfirmations(label, mk)
		}
		var x *inboxWaiter
		var before int64
		if wait > 0 {

			x = s.m.wakes.waitInbox(label, room, watch, o.Rooms...)
			before = s.m.st.InboxVersion(label)
		}
		var w *inboxWindow
		if watch == nil {
			w = newInboxWindow(f, limit)
			if mk != "" {
				w.prior = s.reported.current(mk)
			}
		}
		v, err := s.inbox(ctx, label, room, w)

		if err == nil && mk != "" && len(w.counted) > 0 {
			if now := s.reported.current(mk); now != w.prior {
				w = newInboxWindow(f, limit)
				w.prior = now
				v, err = s.inbox(ctx, label, room, w)
			}
		}
		var preloaded []Entry
		if err == nil && watch != nil {
			preloaded, err = s.lookAtThread(ctx, label, watch, f, &v)
		}
		var report waitReport
		if err == nil && mk != "" {
			report = w.report()
			if report.count == 0 || o.SignalOnly {
				v.Entries = nil
			}
		}
		ends := len(v.Entries) > 0 || report.count > 0
		if watch != nil {
			ends = v.OtherNew
		}
		if err == nil && wait > 0 && (ends || v.ThreadNew) {
			// Before anything is recorded as shown or reported.
			again, err := hold.wait(ctx, s.pendingLists(w, watch, label, v, preloaded, page), x.ch)
			if again {
				s.m.wakes.doneInbox(x)
				if err != nil {
					return InboxView{}, err
				}
				continue
			}
		}
		if err != nil || ends || v.ThreadNew || wait == 0 {
			if x != nil {
				s.m.wakes.doneInbox(x)
			}
			if err == nil && mk != "" {

				if report.count > 0 {

					if group && !report.disjoint(len(w.counted), len(v.Waiting) == 0) &&
						(o.Group >= wait || time.Now().Before(groupUntil)) {
						select {
						case <-ctx.Done():
							return InboxView{}, ctx.Err()
						case <-confirmed:
							if time.Now().Before(deadline) {
								continue
							}
						case <-time.After(time.Until(groupUntil)):
						}
						if o.Group >= wait {
							return InboxView{}, nil
						}
						continue
					}
					if err := s.reportMarked(ctx, label, mk, o.SignalOnly, w, report, &v); err != nil {
						return InboxView{}, err
					}
				}
				return v, err
			}
			if err == nil {
				v, err = page(v)
			}
			if err == nil && watch == nil && !o.Snapshot {
				var gone map[string]bool
				if gone, err = s.showed(ctx, label, withoutRequests(v.Entries), true); len(gone) > 0 && err == nil {
					if v.Entries = withoutKeys(v.Entries, gone); len(v.Entries) == 0 {
						continue
					}
				}
			}
			if err == nil && tell {
				v.Older = o.passed + s.m.passLapsed(ctx, label, w.lapsed)
			}
			if err == nil && watch != nil {
				err = s.threadView(ctx, agent, label, watch, &v, preloaded)
			}
			return v, err
		}

		if stop != nil {
			stop()
			stop, confirmed = nil, nil
		}
		s.m.wakes.setLevels(x, v.levels)
		if s.waiting != nil {
			s.waiting()
		}

		checkMark := mk != "" && len(w.counted) != 0
		ok := waitUntil(ctx, x.ch, deadline, func() bool {
			return before == s.m.st.InboxVersion(label) && v.expiry.stable(s.m.now()) &&
				(!checkMark || s.reported.current(mk) == report.prior)
		})
		ended := time.Now()
		s.m.wakes.doneInbox(x)
		if !ok {
			if err := ctx.Err(); err != nil {
				return v, err
			}

			v, err := page(v)
			if err == nil && watch != nil {
				err = s.threadView(ctx, agent, label, watch, &v, nil)
			}
			return v, err
		}
		if s.fallback != nil {
			select {
			case <-x.ch:
			default:
				s.fallback(label, ended)
			}
		}
	}
}

// reportMarked turns a marked wait's look into its answer: the newest message
// or the batch, the counts, and the token that commits them.
func (s *Surface) reportMarked(ctx context.Context, label, mk string, signalOnly bool, w *inboxWindow, report waitReport, v *InboxView) error {
	if signalOnly {
		v.Batch = report.batch(w.counted)
		v.Overlap = len(w.counted) > report.count
	} else {
		n := []Entry{waitPreview(v.Entries[0])}
		v.Entries = nil
		if err := s.markShortShared(ctx, n); err != nil {
			return err
		}
		v.Newest = &n[0]
		v.ToYou = w.toYou
	}
	v.Unread = report.count
	v.Oldest = w.oldest
	v.Mark = s.prepare(label, mk, w.counted, report, len(v.Waiting) == 0 && !w.filter.wake)
	return nil
}
