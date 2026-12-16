package node

// Reading the inbox: waiting reads, their pages and receipts, and Seen confirming what was read.

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// ---- reading ----

// Inbox shows agent what it has not confirmed, in room or in every
// room, oldest first: at most o.Limit entries and, with o.MaxBytes, what
// that budget holds (InboxOpts.page), waiting up to o.Wait for one. It
// keeps a receipt of each entry it returns, which Seen requires
// (Machine.Showed), and marks nothing seen: Seen confirms. What the page
// leaves out gets no receipt and is counted in More; the next read offers
// it again. With o.Level it first sets that level, once the page as it
// will be at that level fits o.MaxBytes; a read refused for its budget
// changes nothing. An empty answer for a label registered NewLabelWindow ago
// or less that has not confirmed any message yet says, in Earlier, how many
// messages the room held before, and, with every room, in EarlierRooms which
// rooms hold them (F4, D109).
func (s *Surface) Inbox(ctx context.Context, agent, room string, o InboxOpts) (InboxView, error) {
	v, err := s.inboxRead(ctx, agent, room, o)
	if err == nil && len(v.Entries) == 0 && v.More == 0 && o.Level == "" && o.After == "" && !o.Mark && len(o.From) == 0 && len(o.First) == 0 && o.Thread == "" {
		v.Earlier, v.EarlierRooms = s.earlierMessages(ctx, agent, room)
	}
	return v, err
}

// NewLabelWindow is how long after its first registration an agent label
// with an empty inbox is told that earlier messages exist (F4). No store
// data says "this label's first inbox" (an empty read leaves no trace and a
// new table is not worth it), so the registration time stands for it.
const NewLabelWindow = 10 * time.Minute

// MaxEarlier is the most earlier messages counted per room.
const MaxEarlier = 50

// maxEarlierRooms is the most rooms EarlierRooms names (D109).
const maxEarlierRooms = 3

// earlierMessages is how many messages (at most MaxEarlier per room) the
// room, or every room, holds for an agent registered within NewLabelWindow
// that has not confirmed any message yet (no reads row in any room); 0 for
// any other agent or when none. A read of every room also says where they
// are: the rooms holding them, most first, at most maxEarlierRooms, each
// with its label as shown (InboxView.EarlierRooms). It marks nothing and
// is best effort.
func (s *Surface) earlierMessages(ctx context.Context, agent, room string) (int, []EarlierRoom) {
	label, err := s.label(agent)
	if err != nil {
		return 0, nil
	}
	first, ok, err := s.m.st.FirstSeenWithoutReads(ctx, s.agentID(label, s.m.ID))
	if err != nil || !ok || s.m.now().Sub(first) > NewLabelWindow {
		return 0, nil
	}
	if room != "" {
		// A read scoped to a room: the caller knows the room.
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

// earlierIn counts, up to MaxEarlier, the messages of room held before
// first, read from first back, so messages written since cannot crowd them
// out.
func (s *Surface) earlierIn(ctx context.Context, room string, first time.Time) int {
	// ReadHistory uses a strict boundary at millisecond precision.
	at := store.Place{Created: first.Truncate(time.Millisecond).Add(time.Millisecond)}
	var n int
	err := s.m.viewWith(ctx, room, (*roomView).loadMembers, func(v *roomView) error {
		// Plain messages need no body to count. Keep the last position
		// even for hidden authors so a continuation never repeats it.
		resume, err := v.rd.EarlierPlaces(room, at.Created, MaxEarlier, func(p store.Place) bool {
			// History excludes expired originals even if edited later.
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

// NewHereNote is the sentence for an empty inbox of a new label with
// earlier messages in the room: history is the command that shows them.
func NewHereNote(label string, earlier int, history string) string {
	many := strconv.Itoa(earlier) + " earlier messages are"
	switch {
	case earlier >= MaxEarlier:
		many = strconv.Itoa(earlier) + " or more earlier messages are"
	case earlier == 1:
		many = "1 earlier message is"
	}
	return EscapeDisplay(label) + " is new here; " + many + " in " + history + "."
}

func (s *Surface) inboxRead(ctx context.Context, agent, room string, o InboxOpts) (InboxView, error) {
	label, err := s.label(agent)
	if err != nil {
		return InboxView{}, err
	}
	if room != "" {
		if room, err = s.ResolveRoom(ctx, room); err != nil {
			return InboxView{}, err
		}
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
		f.signalOnly = o.SignalOnly
		mk = reportedKey(label, room, f)
	}
	watch, err := s.watchThread(ctx, agent, label, o, f)
	if err != nil {
		return InboxView{}, err
	}
	if wait > 0 {
		// An open wait is what "listening" means (D117); every way out
		// of this call, a cancelled one included, ends it.
		var scope waitScope
		if o.Mark {
			scope = waitScope{room, waitUnfiltered}
			if len(f.from) > 0 || len(f.first) > 0 {
				scope.kind = waitFiltered
			}
		}
		defer s.board.openWait(label, scope)()
	}
	var set []RoomLevel
	if o.Level != "" {
		if err := checkSetLevel(label, o.Level); err != nil {
			return InboxView{}, err
		}
		if set, err = s.Levels(ctx, agent, room, ""); err != nil {
			return InboxView{}, err
		}
		for i := range set {
			set[i].Level = o.Level
		}
		// The look as it will be at the level, so that a page that does
		// not fit is refused before anything is written.
		v, err := s.inbox(ctx, label, room, o.Level, newInboxWindow(f, limit))
		if err == nil {
			v.LevelsSet = set
			v, err = s.pageOf(ctx, o, v, limit, false)
		}
		if err != nil {
			return InboxView{}, err
		}
		if _, err := s.Levels(ctx, agent, room, o.Level); err != nil {
			return InboxView{}, err
		}
		if len(v.Entries) > 0 || wait == 0 {
			// The level kept none of these out (inboxAt), and their
			// receipts now keep it from doing so.
			return v, s.showed(ctx, label, withoutRequests(v.Entries), true)
		}
	}
	start := time.Now()
	deadline := start.Add(wait)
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
			// Register before reading so a concurrent commit wakes us.
			// Only ordinary waits can reuse the scan on a fallback tick.
			x = s.m.wakes.waitInbox(label, room, watch)
			if watch == nil {
				before = s.m.st.InboxVersion(label)
			}
		}
		var w *inboxWindow
		if watch == nil {
			w = newInboxWindow(f, limit)
			if mk != "" {
				w.prior = s.reported.current(mk)
			}
		}
		v, err := s.inbox(ctx, label, room, "", w)
		// An overlapping wait can commit or evict the mark during a
		// scan. Re-select the preview once against the updated set.
		// Keep the same wake registration and the original deadline.
		if err == nil && mk != "" && len(w.counted) > 0 {
			if now := s.reported.current(mk); now != w.prior {
				w = newInboxWindow(f, limit)
				w.prior = now
				v, err = s.inbox(ctx, label, room, "", w)
			}
		}
		v.LevelsSet = set
		var skip map[string]bool
		var preloaded []Entry
		if err == nil && watch != nil {
			// One bounded look at the thread's record heads decides the
			// wait; its own messages are not "other" mail.
			watch.startOther(v.Entries)
			if skip, err = s.inScope(ctx, watch, v.Entries); err == nil {
				v.ThreadNew, err = s.moved(ctx, watch, label)
			}
		}
		if w == nil {
			v.Entries = f.narrow(v.Entries, skip)
		}
		var report waitReport
		if err == nil && mk != "" {
			report = w.report() // D118
			if report.count == 0 || o.SignalOnly {
				v.Entries = nil
			}
		}
		if err == nil && watch != nil {
			// Other mail ends a thread wait only when it arrived after
			// the wait began; what was waiting stays counted, not waited on.
			v.OtherNew = watch.otherArrived(v.Entries)
		}
		ends := len(v.Entries) > 0 || report.count > 0
		if watch != nil {
			ends = v.OtherNew
		}
		if err == nil && v.ThreadNew && !ends {
			// A candidate whose text has not arrived is not in the thread
			// view: it must not end the wait, or the caller would ask at
			// once again. Wait for the next change instead.
			if preloaded, err = s.Thread(ctx, agent, watch.id, ""); err == nil && !s.viewMoved(preloaded, watch, label) {
				v.ThreadNew, preloaded = false, nil
			}
		}
		if err != nil || ends || v.ThreadNew || wait == 0 {
			if x != nil {
				s.m.wakes.doneInbox(x)
			}
			if err == nil && mk != "" {
				// D118: a count, optional preview and commit token. The
				// CLI commits after printing or adapter acceptance.
				if report.count > 0 {
					// A complete, disjoint look can wake a reader immediately.
					// Otherwise look again on confirmation or at the end of
					// the original window, before preparing any mark.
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
					if !o.SignalOnly {
						n := []Entry{waitPreview(v.Entries[0])}
						v.Entries = nil
						if err := s.markShortShared(ctx, n); err != nil {
							return InboxView{}, err
						}
						v.Newest = &n[0]
					} else {
						// Include previously reported matches too. After a restart
						// the daemon considers the entire visible set fresh.
						v.Batch = report.batch(w.counted)
						v.Overlap = len(w.counted) > report.count
					}
					v.Unread = report.count
					v.Mark = s.prepare(label, mk, w.counted, report, len(v.Waiting) == 0)
				}
				return v, err
			}
			if err == nil {
				v, err = s.pageOf(ctx, o, v, limit, set != nil)
			}
			if err == nil && watch == nil {
				err = s.showed(ctx, label, withoutRequests(v.Entries), true)
			}
			if err == nil && watch != nil {
				err = s.threadView(ctx, agent, label, watch, &v, preloaded)
			}
			return v, err
		}
		// Idle waits need only the inbox wake. Re-arm before the next
		// scan if a confirmation could still shorten the pause.
		if stop != nil {
			stop()
			stop, confirmed = nil, nil
		}
		s.m.wakes.setLevels(x, v.levels)
		if s.waiting != nil {
			s.waiting()
		}
		// Nothing matched. Filters are fixed for this call, but a
		// notification mark can change or disappear without a write.
		checkMark := mk != "" && len(w.counted) != 0
		ok := waitUntil(ctx, x.ch, deadline, func() bool {
			return watch == nil && len(v.Waiting) == 0 &&
				before == s.m.st.InboxVersion(label) && v.expiry.stable(s.m.now()) &&
				(!checkMark || s.reported.current(mk) == report.prior)
		})
		ended := time.Now()
		s.m.wakes.doneInbox(x)
		if !ok {
			if err := ctx.Err(); err != nil {
				return v, err
			}
			// The wait ended with nothing: the view returned is sized
			// too, since what it shows (streams still fetching, more)
			// may have grown while it waited.
			v, err := s.pageOf(ctx, o, v, limit, set != nil)
			if err == nil && watch != nil {
				err = s.threadView(ctx, agent, label, watch, &v, nil)
			}
			return v, err
		}
		if s.fallback != nil {
			select {
			case <-x.ch:
			default: // the fallback look: no wake came by ended
				s.fallback(label, ended)
			}
		}
	}
}

// inbox selects candidates before paying for parent previews and files.
// A nil window leaves filtering to the caller, which needs the full set.
func (s *Surface) inbox(ctx context.Context, label, room, level string, w *inboxWindow) (InboxView, error) {
	rs, err := s.readRooms(ctx, room)
	if err != nil {
		return InboxView{}, err
	}
	out, err := s.rawInbox(ctx, label, rs, level, w)
	if err != nil {
		return InboxView{}, err
	}
	if w != nil {
		out.More = w.more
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
	// All-room reads already have the complete label snapshot. A scoped
	// read has only an ID, and only the local label is fixed.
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

// rawInbox returns the sorted entries before adding room labels and
// disambiguating machine IDs for each view.
func (s *Surface) rawInbox(ctx context.Context, label string, rs []store.LogRoom, level string, w *inboxWindow) (InboxView, error) {
	if s.scanned != nil {
		defer s.scanned(len(rs), time.Now())
	}
	out := InboxView{levels: make(map[string]string, len(rs))}
	for _, r := range rs {
		v, err := s.m.inboxAt(ctx, r.ID, label, level, w, true, out.levels)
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

// pageOf is o.page of v, after marking the entries within limit whose
// short ids would not resolve, so that the page is measured as shown.
func (s *Surface) pageOf(ctx context.Context, o InboxOpts, v InboxView, limit int, levelSet bool) (InboxView, error) {
	if err := s.markShortShared(ctx, v.Entries[:min(limit, len(v.Entries))]); err != nil {
		return InboxView{}, err
	}
	return o.page(v, limit, levelSet)
}

// withoutRequests leaves out request entries, which keep no receipt.
func withoutRequests(es []Entry) []Entry {
	out := make([]Entry, 0, len(es))
	for _, e := range es {
		if e.Kind != EntryRequest {
			out = append(out, e)
		}
	}
	return out
}

// Listed keeps a receipt for agent of entries a surface listed to it from
// its inbox by other means than Inbox (the page's questions), so that Seen
// accepts them.
func (s *Surface) Listed(ctx context.Context, agent string, es []Entry) error {
	label, err := s.label(agent)
	if err != nil {
		return err
	}
	return s.showed(ctx, label, es, true)
}

// showed records, room by room, what a read returned to agent label
// (Machine.Showed): a full inbox listing, or another view.
func (s *Surface) showed(ctx context.Context, label string, es []Entry, inbox bool) error {
	byRoom := map[string][]Entry{}
	var order []string
	for _, e := range es {
		if byRoom[e.Room] == nil {
			order = append(order, e.Room)
		}
		byRoom[e.Room] = append(byRoom[e.Room], e)
	}
	for _, room := range order {
		if err := s.m.Showed(ctx, room, label, byRoom[room], inbox); err != nil {
			return err
		}
	}
	return nil
}

// Seen confirms what the inbox showed agent: each key with its version.
// Resolve record keys together, then validate receipts inside each
// room's write transaction. Results stay in the caller's order.
// A key of a room set aside is left unconfirmed (SeenNotShown).
func (s *Surface) Seen(ctx context.Context, agent string, reads []store.Read) ([]SeenResult, error) {
	label, err := s.label(agent)
	if err != nil {
		return nil, err
	}
	res, err := s.seen(ctx, label, reads)
	if err == nil {
		s.reported.confirmed(label, res)
	}
	return res, err
}

// SeenNext confirms a page and performs the immediate follow-up read
// requested by the local API. Keep grouping when that read already
// returns mail. An error reading the next page cannot undo Seen (D133).
func (s *Surface) SeenNext(ctx context.Context, agent string, reads []store.Read, room string, o InboxOpts) ([]SeenResult, InboxView, error) {
	label, err := s.label(agent)
	if err != nil {
		return nil, InboxView{}, err
	}
	res, err := s.seen(ctx, label, reads)
	if err != nil {
		return nil, InboxView{}, err
	}
	next, err := s.Inbox(ctx, agent, room, o)
	if err != nil || len(next.Entries) == 0 {
		s.reported.confirmed(label, res)
	}
	return res, next, err
}

func (s *Surface) seen(ctx context.Context, label string, reads []store.Read) ([]SeenResult, error) {
	ids := make([]string, 0, len(reads))
	for _, rd := range reads {
		if !strings.HasPrefix(rd.Key, "q_") {
			_, id := cutNotice(rd.Key)
			ids = append(ids, id)
		}
	}
	rooms, err := s.m.st.RecordRooms(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]SeenResult, len(reads))
	byRoom := map[string][]int{}
	var order []string
	for i, rd := range reads {
		out[i] = SeenResult{Key: rd.Key, Version: rd.Version, Reason: SeenNotShown}
		if strings.HasPrefix(rd.Key, "q_") {
			if out[i], err = s.seenRequest(ctx, label, rd.Key); err != nil {
				return nil, err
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
			// Machine.Seen refuses a room set aside. Its keys keep
			// SeenNotShown, so the other rooms are still confirmed.
			continue
		}
		idx := byRoom[room]
		rs := make([]store.Read, len(idx))
		for k, i := range idx {
			rs[k] = reads[i]
		}
		res, err := s.m.Seen(ctx, room, label, rs)
		if err != nil {
			return nil, err
		}
		for k, i := range idx {
			if k < len(res) {
				out[i] = res[k]
			}
		}
	}
	return out, nil
}

// plainRoomLabel reports whether l is letters, digits, '.', '_' and '-'
// only, so a command line keeps it one word as written.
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

// threadView loads the watched thread as the thread view shows it, in the
// same call that decided the wait, and settles ThreadNew by that view, so
// what is printed and what is reported agree. ThreadHead is the baseline,
// fixed when the first call began.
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
