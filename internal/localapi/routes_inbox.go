package localapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func inboxRoutes(mux *route, s *node.Surface) {
	respOf := func(v node.InboxView) InboxResp {
		out := InboxResp{Entries: entriesOf(v.Entries), Waiting: make([]Wait, node.Streams(v.Waiting)), More: v.More, MoreToYou: v.MoreToYou, Older: v.Older, Earlier: v.Earlier, EarlierRooms: earlierRoomsOf(v.EarlierRooms), Filtered: roomLevelsOf(v.Filtered), ThreadNew: v.ThreadNew, ThreadHead: v.ThreadHead, OtherNew: v.OtherNew, OtherHead: v.OtherHead, ThreadEntries: entriesOf(v.ThreadEntries)}
		return out
	}
	inboxOpts := func(r InboxReq) node.InboxOpts {
		o := node.InboxOpts{Rooms: r.Rooms, Limit: r.Limit, MaxBytes: r.MaxBytes, Ceiling: r.Ceiling,
			After: r.After, From: r.From, First: r.First, NotFrom: r.NotFrom, NotFirst: r.NotFirst, Thread: r.Thread, ThreadAfter: r.ThreadAfter, OtherAfter: r.OtherAfter, Mark: r.WaitMark, Snapshot: r.Snapshot, Older: r.Older, Listen: r.Listen.opts()}
		if r.MaxBytes != 0 && r.AsSent {
			o.Size = func(v node.InboxView) int { return sentSize(respOf(v)) }
		} else if r.MaxBytes != 0 {
			local := s.LocalRoom()
			o.Fit = func(v node.InboxView, budget int) (int, int) {
				return fitInbox(v, budget, local, r.CompactPreviews)
			}
			o.Size = func(v node.InboxView) int {
				return toolPageSize(inboxForSizing(v, local, r.CompactPreviews))
			}
		}
		return o
	}
	noLevel := func(r InboxReq) error {
		if r.Level == "" {
			return nil
		}
		return userErr("inbox no longer sets a level: use the level call (restart a session that runs an older a2p2)")
	}
	inbox := func(ctx context.Context, r InboxReq) (InboxResp, error) {
		if err := noLevel(r); err != nil {
			return InboxResp{}, err
		}
		wait, err := waitOf(r.WaitMS)
		if err != nil {
			return InboxResp{}, err
		}
		o := inboxOpts(r)
		o.Wait = wait
		v, err := s.Inbox(ctx, r.Agent, r.Room, o)
		return respOf(v), err
	}

	handle(mux, "inbox", func(ctx context.Context, r InboxReq) (InboxResp, error) {
		if r.WaitMark || r.SignalOnly || r.GroupMS != 0 || r.Wake {
			return InboxResp{}, &node.UserError{Code: node.ErrorInvalid, Msg: "wait_mark, signal_only and group_ms require inbox_mark"}
		}
		if r.Filtered() {
			return InboxResp{}, &node.UserError{Code: node.ErrorInvalid, Msg: "rooms, after, from, first and thread go to inbox_wait"}
		}
		return inbox(ctx, r)
	})
	handle(mux, "inbox_wait", func(ctx context.Context, r InboxReq) (InboxResp, error) {
		if r.WaitMark || r.SignalOnly || r.GroupMS != 0 || r.Wake {
			return InboxResp{}, &node.UserError{Code: node.ErrorInvalid, Msg: "wait_mark, signal_only and group_ms require inbox_mark"}
		}
		return inbox(ctx, r)
	})
	mark := func(ctx context.Context, r InboxReq) (MarkResp, error) {
		if err := noLevel(r); err != nil {
			return MarkResp{}, err
		}
		if r.GroupMS < 0 || r.GroupMS > 8000 || r.GroupMS != 0 && !r.SignalOnly {
			return MarkResp{}, userErr("group_ms requires signal_only and must be 0 to 8000")
		}
		if !r.WaitMark {
			return MarkResp{}, &node.UserError{Code: node.ErrorInvalid, Msg: "inbox_mark takes wait_mark"}
		}
		wait, err := waitOf(r.WaitMS)
		if err != nil {
			return MarkResp{}, err
		}
		o := node.InboxOpts{Rooms: r.Rooms, Limit: r.Limit, Wait: wait, MaxBytes: r.MaxBytes, Ceiling: r.Ceiling, After: r.After,
			From: r.From, First: r.First, NotFrom: r.NotFrom, NotFirst: r.NotFirst, Thread: r.Thread, ThreadAfter: r.ThreadAfter, OtherAfter: r.OtherAfter, Mark: true, Snapshot: r.Snapshot, SignalOnly: r.SignalOnly, Wake: r.Wake, Listen: r.Listen.opts(), Group: time.Duration(r.GroupMS) * time.Millisecond}
		v, err := s.Inbox(ctx, r.Agent, r.Room, o)
		out := MarkResp{Unread: v.Unread, ToYou: v.ToYou, Mark: v.Mark, SignalOnly: r.SignalOnly, Batch: v.Batch, Overlap: v.Overlap, Oldest: Time(v.Oldest)}
		if v.Newest != nil {
			n := entriesOf([]node.Entry{*v.Newest})
			out.Newest = &n[0]
		}
		return out, err
	}
	handle(mux, "inbox_mark", func(ctx context.Context, r InboxReq) (MarkResp, error) {
		r.Wake = false
		return mark(ctx, r)
	})
	handle(mux, "inbox_wake", func(ctx context.Context, r InboxReq) (MarkResp, error) {
		r.Wake = true
		return mark(ctx, r)
	})
	handle(mux, "inbox_mark_commit", func(ctx context.Context, r MarkCommitReq) (MarkCommitResp, error) {
		ok, err := s.CommitMark(r.Agent, r.Mark)
		return MarkCommitResp{Unconfirmed: !ok}, err
	})
	handle(mux, "view_page", viewPage(s))
	handle(mux, "thread", func(ctx context.Context, r ThreadReq) (Entries, error) {
		if strings.TrimSpace(r.ID) == "" {
			return Entries{}, &node.UserError{Code: node.ErrorInvalid, Msg: "thread requires a message id"}
		}
		if r.MaxBytes != 0 {
			es, _, gap, partial, err := viewEntries(ctx, s, ViewReq{Agent: r.Agent, Thread: r.ID, After: r.After, Before: r.Before,
				MaxBytes: r.MaxBytes, Soft: r.Soft, Ends: r.Ends}, s.LocalRoom())
			return Entries{Entries: entriesOf(es), More: partial, Gap: gap}, err
		}
		if r.Before != "" {
			return Entries{}, &node.UserError{Code: node.ErrorInvalid, Msg: "thread before requires max_bytes"}
		}
		es, err := s.Thread(ctx, r.Agent, r.ID, r.After)
		return Entries{Entries: entriesOf(es)}, err
	})
	handle(mux, "seen", func(ctx context.Context, r SeenReq) (SeenResp, error) {
		if len(r.Entries) > node.MaxInboxLimit {
			return SeenResp{}, &node.UserError{Code: node.ErrorInvalid, Msg: fmt.Sprintf("seen takes at most %d entries in one call", node.MaxInboxLimit)}
		}
		if q := r.Next; q != nil {
			if len(q.Rooms) > 0 || q.Agent != r.Agent || q.WaitMS != 0 || q.Level != "" || q.WaitMark || q.SignalOnly || q.GroupMS != 0 || q.After != "" || q.Thread != "" || q.ThreadAfter != "" || q.OtherAfter != "" {
				return SeenResp{}, &node.UserError{Code: node.ErrorInvalid, Msg: "seen next requires an immediate unread page for the same agent"}
			}
			if q.Limit < 0 {
				return SeenResp{}, &node.UserError{Code: node.ErrorInvalid, Msg: "limit must not be negative"}
			}
			budget := node.InboxOpts{MaxBytes: q.MaxBytes, Ceiling: q.Ceiling}
			if err := budget.CheckBudget(); err != nil {
				return SeenResp{}, err
			}
			if err := node.CheckInboxFilters(q.From, q.First); err != nil {
				return SeenResp{}, err
			}
			if len(q.NotFirst) > 0 || len(q.NotFrom) > 0 {
				return SeenResp{}, &node.UserError{Code: node.ErrorInvalid, Msg: "seen next takes no not_first or not_from"}
			}
		}
		reads := make([]store.Read, 0, len(r.Entries))
		for _, e := range r.Entries {
			reads = append(reads, store.Read{Key: e.Key, Version: e.Version})
		}
		out := SeenResp{Results: []SeenResult{}}
		if q := r.Next; q != nil {
			res, page, err := s.SeenNext(ctx, r.Agent, reads, q.Room, inboxOpts(*q))
			for _, x := range res {
				if x.Confirmed {
					out.Confirmed++
				}
			}
			if err != nil {
				var refusal *node.UserError
				if out.Confirmed > 0 && errors.As(err, &refusal) {
					failure := *refusal
					failure.Msg = AfterConfirmation(out.Confirmed, failure.Msg)
					return SeenResp{}, &failure
				}
				return SeenResp{}, err
			}
			v := respOf(page)
			out.Next = &v
			return out, nil
		}
		res, err := s.Seen(ctx, r.Agent, reads)
		if err != nil {
			return SeenResp{}, err
		}
		for _, x := range res {
			out.Results = append(out.Results, SeenResult{Key: x.Key, OK: x.Confirmed, Reason: x.Reason, Full: x.Full})
		}
		return out, nil
	})
	handle(mux, "ack", func(ctx context.Context, r AckReq) (AckResp, error) {
		h, err := s.Ack(ctx, r.Agent, r.ID, "")
		return AckResp{Handled: h.ID, Already: h.Already}, err
	})
	handle(mux, "history", func(ctx context.Context, r HistoryReq) (Entries, error) {
		if r.Skipped {
			es, err := s.Skipped(ctx, r.Agent, r.Room, r.Before, r.Limit)
			return Entries{Entries: entriesOf(es)}, err
		}
		var fit func([]node.Entry) int
		if r.MaxBytes != 0 {
			if r.MaxBytes < node.MinInboxBytes || r.MaxBytes > node.MaxInboxBytes {
				return Entries{}, &node.UserError{Code: node.ErrorInvalid, Msg: fmt.Sprintf("max_bytes is %d to %d", node.MinInboxBytes, node.MaxInboxBytes)}
			}
			fit = func(es []node.Entry) int { return fitting(es, r.MaxBytes) }
		}
		es, cut, err := s.Page(ctx, r.Agent, r.Room, r.Match, r.Before, r.Limit, r.From, fit)
		return Entries{Entries: entriesOf(es), More: cut}, err
	})
	handle(mux, "level", func(ctx context.Context, r LevelReq) (LevelResp, error) {
		ls, err := s.Levels(ctx, r.Agent, r.Room, r.Level)
		out := LevelResp{Levels: roomLevelsOf(ls)}
		if out.Levels == nil {
			out.Levels = []RoomLevel{}
		}
		if err == nil {
			out.NewRooms, err = s.NewRoomLevel(ctx, r.Agent)
		}
		return out, err
	})
	handle(mux, "unread", func(ctx context.Context, r UnreadReq) (Unread, error) {
		id := r.Agent
		if id == "" {
			as, err := s.AgentsFor(ctx, core.CleanLabel(r.Harness), r.Label, r.Cwd)
			if err != nil || len(as) != 1 {
				return unreadOfSeveral(ctx, s, as, r.Room, err)
			}
			id = as[0].ID
		}
		u, err := s.Unread(ctx, id, r.Room, r.Lines)
		out := Unread{Agent: u.Agent, Count: u.Count, ToYou: u.ToYou, FileDecisions: u.FileDecisions,
			From: u.From, FromHere: append([]string{}, u.FromHere...)}
		if label, _, _ := strings.Cut(u.Agent, "@"); label != "" {
			if out.NoListener = u.Count > 0 && !s.Listening(label); out.NoListener {
				l := s.Listener(label)
				out.Listener = &l
			}
			out.UsesA2P2 = s.UsesA2P2(ctx, label)
		}
		for _, c := range u.Rooms {
			out.Rooms = append(out.Rooms, RoomCount{Room: c.Room, Label: c.Label, Count: c.Count, ToYou: c.ToYou})
		}
		for _, f := range u.First {
			out.First = append(out.First, FirstLine{ID: f.ID, Room: f.Room, From: f.From, ChangedBy: f.ChangedBy, Edited: f.Edited, FromThisMachine: f.Here, IDShared: f.IDShared, IDsFull: f.IDsFull, Line: f.Line})
		}
		return out, err
	})
}

// unreadOfSeveral answers a hook of a folder that no single agent uses.
func unreadOfSeveral(ctx context.Context, s *node.Surface, as []store.Agent, room string, err error) (Unread, error) {
	out := Unread{FromHere: []string{}}
	for _, a := range as {
		u, err := s.Unread(ctx, a.ID, room, false)
		if err != nil {
			return out, err
		}
		if u.Count > 0 {
			out.Several = append(out.Several, AgentCount{Agent: a.ID, Count: u.Count})
		}
	}
	return out, err
}

func (l *ListenReq) opts() node.ListenOpts {
	if l == nil {
		return node.ListenOpts{}
	}
	return node.ListenOpts{Kind: l.Kind, Since: l.Since, Until: l.Until, Again: l.Again}
}

// sentSize is the size of the response itself, plus what a text rendering adds
// where it prints a string longer than the response carries it: hidden
// characters are written out and each line of a body is indented.
func sentSize(r InboxResp) int {
	var n byteCount
	if err := encodeToolJSON(&n, r); err != nil {
		return node.MaxInboxBytes + 1
	}
	size := int(n)
	for _, e := range r.Entries {
		text := display.EscapeDisplayText(e.Text)
		size += printedExtra(e.Text, len(text)+len("    ")*strings.Count(text, "\n"))
		others := append([]string{e.ParentLine, e.Reason}, e.Choices...)
		for _, f := range e.Files {
			others = append(others, f.Name)
		}
		for _, s := range others {
			size += printedExtra(s, len(display.EscapeDisplay(s)))
		}
	}
	return size
}

func printedExtra(sent string, printed int) int {
	var n byteCount
	if err := encodeToolJSON(&n, sent); err != nil {
		return node.MaxInboxBytes + 1
	}
	return max(0, printed-int(n))
}

// fitting is how many of the newest entries a page of budget bytes holds, and
// at least one.
func fitting(es []node.Entry, budget int) int {
	n := 0
	for ; n < len(es); n++ {
		b, err := json.Marshal(EntryOf(es[len(es)-1-n]))
		if budget -= len(b); err != nil || budget < 0 && n > 0 {
			break
		}
	}
	return n
}
