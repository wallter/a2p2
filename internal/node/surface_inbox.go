package node

import (
	"context"
	"errors"
	"github.com/wallter/a2p2/internal/display"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/store"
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

const NewLabelWindow = 10 * time.Minute

const MaxEarlier = 50

const maxEarlierRooms = 3

func (s *Surface) filteredLevels(ctx context.Context, levels map[string]string) []RoomLevel {
	has := false
	for _, l := range levels {
		if l != "" && l != store.LevelAll {
			has = true
			break
		}
	}
	if !has {
		return nil
	}
	rs, err := s.readRooms(ctx, "")
	if err != nil {
		return nil
	}
	shown := s.shownLabels(rs)
	out := make([]RoomLevel, 0, len(levels))
	for _, r := range rs {
		l, ok := levels[r.ID]
		if !ok || l == "" || l == store.LevelAll {
			continue
		}
		out = append(out, RoomLevel{Room: r.ID, Label: shown[r.ID], Level: l})
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Room == s.local) != (out[j].Room == s.local) {
			return out[i].Room == s.local
		}
		if out[i].Label != out[j].Label {
			return out[i].Label < out[j].Label
		}
		return out[i].Room < out[j].Room
	})
	return out
}

func includesRoom(rooms []string, id string) bool {
	if len(rooms) == 0 {
		return true
	}
	_, ok := slices.BinarySearch(rooms, id)
	return ok
}

func (s *Surface) earlierMessages(ctx context.Context, agent, room string, rooms ...string) (int, []EarlierRoom) {
	label, err := s.label(agent)
	if err != nil {
		return 0, nil
	}
	first, ok, err := s.m.st.FirstSeenWithoutReads(ctx, s.agentID(label, s.m.ID))
	if err != nil || !ok || s.m.now().Sub(first) > NewLabelWindow {
		return 0, nil
	}
	if room != "" {

		id, err := s.ResolveRoom(ctx, room)
		if err != nil {
			return 0, nil
		}
		return s.earlierIn(ctx, id, first), nil
	}
	rs, err := s.readRooms(ctx, "")
	if err != nil {
		return 0, nil
	}
	shown := s.shownLabels(rs)
	type held struct {
		label, id string
		n         int
	}
	var counts []held
	n := 0
	for _, r := range rs {
		if !includesRoom(rooms, r.ID) {
			continue
		}
		if c := s.earlierIn(ctx, r.ID, first); c > 0 {
			counts = append(counts, held{shown[r.ID], r.ID, c})
			n += c
		}
	}
	sort.SliceStable(counts, func(i, j int) bool { return counts[i].n > counts[j].n })
	out := make([]EarlierRoom, 0, min(len(counts), maxEarlierRooms))
	for _, c := range counts[:min(len(counts), maxEarlierRooms)] {
		sel := c.id
		if plainRoomLabel(c.label) {
			if got, err := s.resolveRoomIn(c.label, rs, shown); err == nil && got == c.id {
				sel = c.label
			}
		}
		out = append(out, EarlierRoom{Label: c.label, Select: sel, Count: c.n})
	}
	return n, out
}

func (s *Surface) earlierIn(ctx context.Context, room string, first time.Time) int {

	at := store.Place{Created: first.Truncate(time.Millisecond).Add(time.Millisecond)}
	var n int
	err := s.m.viewWith(ctx, room, (*roomView).loadMembers, func(v *roomView) error {

		resume, err := v.rd.EarlierPlaces(room, at.Created, MaxEarlier, func(p store.Place) bool {

			if store.TextExpired(p.Created, v.now) {
				v.expiry.clockOnly = true
				return false
			}
			at = p
			if !v.hidden(p.Author) {
				n++
			}
			return true
		})
		if err != nil || !resume || n == MaxEarlier {
			return err
		}
		more, err := v.walkHistory(at, MaxEarlier-n, "", nil)
		n += more
		return err
	})
	if err != nil {
		return 0
	}
	return n
}

func NewHereNote(label string, earlier int, history string) string {
	many := strconv.Itoa(earlier) + " earlier messages are"
	switch {
	case earlier >= MaxEarlier:
		many = strconv.Itoa(earlier) + " or more earlier messages are"
	case earlier == 1:
		many = "1 earlier message is"
	}
	return display.EscapeDisplay(label) + " is new here; " + many + " in " + history + "."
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
		out.More, out.MoreToYou = w.more, w.moreToYou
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
	if s.scanned != nil {
		defer s.scanned(len(rs), time.Now())
	}
	out := InboxView{levels: make(map[string]string, len(rs))}
	for _, r := range rs {
		v, err := s.m.inboxAt(ctx, r.ID, label, w, true, out.levels)
		if errors.Is(err, ErrUnknownAgent) {
			return InboxView{}, codedErr(ErrorNotRegistered, "agent %s is not registered; call register first", s.agentID(label, s.m.ID))
		}
		if err != nil {
			return InboxView{}, err
		}
		out.Entries = w.merge(out.Entries, v.Entries)
		out.Waiting = append(out.Waiting, v.Waiting...)
		out.expiry.merge(v.expiry)
	}
	sortEntries(out.Entries)
	return out, nil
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

func (s *Surface) Listed(ctx context.Context, agent string, es []Entry) error {
	label, err := s.label(agent)
	if err != nil {
		return err
	}
	_, err = s.showed(ctx, label, es, true)
	return err
}

func (s *Surface) showed(ctx context.Context, label string, es []Entry, inbox bool) (map[string]bool, error) {
	byRoom, gone := map[string][]Entry{}, map[string]bool{}
	var order []string
	for _, e := range es {
		if byRoom[e.Room] == nil {
			order = append(order, e.Room)
		}
		byRoom[e.Room] = append(byRoom[e.Room], e)
	}
	for _, room := range order {
		keys, err := s.m.showed(ctx, room, label, byRoom[room], inbox)
		if err != nil {
			return nil, err
		}
		maps.Copy(gone, keys)
	}
	return gone, nil
}

func (s *Surface) Seen(ctx context.Context, agent string, reads []store.Read) ([]SeenResult, error) {
	label, err := s.label(agent)
	if err != nil {
		return nil, err
	}
	res, _, err := s.seen(ctx, label, reads)
	if err == nil {
		s.reported.confirmed(label, res)
	}
	return res, err
}

func (s *Surface) SeenNext(ctx context.Context, agent string, reads []store.Read, room string, o InboxOpts) ([]SeenResult, InboxView, error) {
	label, err := s.label(agent)
	if err != nil {
		return nil, InboxView{}, err
	}
	res, passed, err := s.seen(ctx, label, reads)
	if err != nil {
		return nil, InboxView{}, err
	}
	o.passed = passed
	next, err := s.Inbox(ctx, agent, room, o)
	if err != nil || len(next.Entries) == 0 {
		s.reported.confirmed(label, res)
	}
	return res, next, err
}

func (s *Surface) seen(ctx context.Context, label string, reads []store.Read) (out []SeenResult, older int, err error) {
	reads, shared, err := s.fullKeys(ctx, reads)
	if err != nil {
		return nil, 0, err
	}
	ids := make([]string, 0, len(reads))
	for _, rd := range reads {
		if !strings.HasPrefix(rd.Key, "q_") {
			_, id := cutNotice(rd.Key)
			ids = append(ids, id)
		}
	}
	rooms, err := s.m.st.RecordRooms(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	out = make([]SeenResult, len(reads))
	byRoom := map[string][]int{}
	var order []string
	for i, rd := range reads {
		out[i] = SeenResult{Key: rd.Key, Version: rd.Version, Reason: SeenNotShown}
		if full := shared[i]; full != nil {
			out[i].Reason, out[i].Full = SeenAmbiguous, full
			continue
		}
		if strings.HasPrefix(rd.Key, "q_") {
			if out[i], err = s.seenRequest(ctx, label, rd.Key); err != nil {
				return nil, 0, err
			}
			continue
		}
		_, id := cutNotice(rd.Key)
		room, ok := rooms[id]
		if !ok {
			continue
		}
		if byRoom[room] == nil {
			order = append(order, room)
		}
		byRoom[room] = append(byRoom[room], i)
	}
	for _, room := range order {
		if s.r != nil && s.r.isQuarantined(room) {

			continue
		}
		idx := byRoom[room]
		rs := make([]store.Read, len(idx))
		for k, i := range idx {
			rs[k] = reads[i]
		}
		res, n, err := s.m.seen(ctx, room, label, rs)
		if err != nil {
			return nil, 0, err
		}
		older += n
		for k, i := range idx {
			if k < len(res) {
				out[i] = res[k]
			}
		}
	}
	return out, older, nil
}

func plainRoomLabel(l string) bool {
	if l == "" {
		return false
	}
	for _, c := range l {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}
