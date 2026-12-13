package node

// Reading the inbox: waiting reads, their pages and receipts, and Seen confirming what was read.

import (
	"context"
	"errors"
	"maps"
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
// messages the room held before (F4).
func (s *Surface) Inbox(ctx context.Context, agent, room string, o InboxOpts) (InboxView, error) {
	v, err := s.inboxRead(ctx, agent, room, o)
	if err == nil && len(v.Entries) == 0 && v.More == 0 && o.Level == "" {
		v.Earlier = s.earlierMessages(ctx, agent, room)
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

// earlierMessages is how many messages (at most MaxEarlier per room) the
// room, or every room, holds for an agent registered within NewLabelWindow
// that has not confirmed any message yet (no reads row in any room); 0 for
// any other agent or when none. It marks nothing and is best effort.
func (s *Surface) earlierMessages(ctx context.Context, agent, room string) int {
	label, err := s.label(agent)
	if err != nil {
		return 0
	}
	agents, err := s.m.st.Agents(ctx)
	if err != nil {
		return 0
	}
	fresh := false
	var first time.Time
	for _, a := range agents {
		if a.Label == label && s.m.now().Sub(a.FirstSeen) <= NewLabelWindow {
			fresh, first = true, a.FirstSeen
		}
	}
	if !fresh {
		return 0
	}
	confirmed := false
	if err := s.m.st.View(ctx, func(rd *store.Reader) (err error) {
		confirmed, err = rd.HasRead(label)
		return err
	}); err != nil || confirmed {
		return 0
	}
	var ids []string
	if room != "" {
		ids = []string{room}
	} else if rs, err := s.rooms(ctx); err == nil {
		for _, r := range rs {
			ids = append(ids, r.ID)
		}
	}
	n := 0
	for _, id := range ids {
		n += s.earlierIn(ctx, id, first)
	}
	return n
}

// earlierPages bounds the pages of history earlierIn reads in one room:
// messages written after the label registered are paged past, and a label
// is new for NewLabelWindow only, so a few pages hold them.
const earlierPages = 4

// earlierIn counts, up to MaxEarlier, the messages of room held before
// first, paging back past those written since, at most earlierPages pages.
func (s *Surface) earlierIn(ctx context.Context, room string, first time.Time) int {
	n, before := 0, ""
	for range earlierPages {
		es, err := s.History(ctx, "", room, before, MaxEarlier)
		if err != nil || len(es) == 0 {
			return n
		}
		for _, e := range es {
			if !e.Created.After(first) { // held before the label registered
				n++
			}
		}
		if n >= MaxEarlier || len(es) < MaxEarlier {
			return min(n, MaxEarlier)
		}
		before = es[0].ID // oldest first: page back from it
	}
	return min(n, MaxEarlier)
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
		v, err := s.inbox(ctx, label, room, o.Level)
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
	deadline := time.Now().Add(wait)
	for {
		// Registered before the look, so that a change committed after it
		// wakes this call (roomWakes.waitInbox).
		x := s.m.wakes.waitInbox(label, room)
		v, err := s.inbox(ctx, label, room, "")
		v.LevelsSet = set
		if err != nil || len(v.Entries) > 0 || wait == 0 {
			s.m.wakes.doneInbox(x)
			if err == nil {
				v, err = s.pageOf(ctx, o, v, limit, set != nil)
			}
			if err == nil {
				err = s.showed(ctx, label, withoutRequests(v.Entries), true)
			}
			return v, err
		}
		s.m.wakes.setLevels(x, v.levels)
		if s.waiting != nil {
			s.waiting()
		}
		ok := waitAny(ctx, []<-chan struct{}{x.ch}, deadline)
		ended := time.Now()
		s.m.wakes.doneInbox(x)
		if !ok {
			if err := ctx.Err(); err != nil {
				return v, err
			}
			// The wait ended with nothing: the view returned is sized
			// too, since what it shows (streams still fetching, more)
			// may have grown while it waited.
			return s.pageOf(ctx, o, v, limit, set != nil)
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

// inbox is every entry agent label has not confirmed, in room or in every
// room, sorted: at its level, or as it will be at level when not "".
func (s *Surface) inbox(ctx context.Context, label, room, level string) (InboxView, error) {
	var ids []string
	if room != "" {
		ids = []string{room}
	} else {
		rs, err := s.rooms(ctx)
		if err != nil {
			return InboxView{}, err
		}
		for _, r := range rs {
			ids = append(ids, r.ID)
		}
	}
	if s.scanned != nil {
		defer s.scanned(len(ids), time.Now())
	}
	var out InboxView
	for _, id := range ids {
		v, err := s.m.inboxAt(ctx, id, label, level)
		if errors.Is(err, ErrUnknownAgent) {
			return InboxView{}, codedErr(ErrorNotRegistered, "agent %s is not registered; call register first", s.agentID(label, s.m.ID))
		}
		if err != nil {
			return InboxView{}, err
		}
		out.Entries = append(out.Entries, v.Entries...)
		out.Waiting = append(out.Waiting, v.Waiting...)
		if out.levels == nil {
			out.levels = map[string]string{}
		}
		maps.Copy(out.levels, v.levels)
	}
	reqs, err := s.requestEntries(ctx, label, room)
	if err != nil {
		return InboxView{}, err
	}
	out.Entries = append(out.Entries, reqs...)
	sortEntries(out.Entries)
	// Every unread entry: short ids are checked only for those a page
	// may carry (pageOf), not for all of them.
	out.Entries, err = s.listed(ctx, out.Entries, nil)
	return out, err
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
// A key is looked up in every room; results come back in the given order.
// A key of a room set aside is left unconfirmed (SeenNotShown).
func (s *Surface) Seen(ctx context.Context, agent string, reads []store.Read) ([]SeenResult, error) {
	label, err := s.label(agent)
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
		room, err := s.roomOf(ctx, rd.Key)
		if errors.Is(err, ErrNotHeld) {
			continue
		}
		if err != nil {
			return nil, err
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
