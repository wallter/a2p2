package localapi

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func inboxRoutes(calls CallTable, s *node.Surface) {
	respOf := func(v node.InboxView) InboxResp {
		fetching, dated := s.Fetching(v.Waiting)
		return InboxResp{Entries: EntriesOf(v.Entries), Waiting: make([]Wait, fetching), Clock: dated, More: v.More, MoreToYou: v.MoreToYou,
			Older: v.Older, LeftOut: v.LeftOut, Earlier: v.Earlier, EarlierRooms: earlierRoomsOf(v.EarlierRooms)}
	}
	optsOf := func(r InboxReq) (node.InboxOpts, error) {
		wait, err := waitOf(r.WaitMS)
		o := node.InboxOpts{Rooms: r.Rooms, Limit: r.Limit, Wait: wait, MaxBytes: r.MaxBytes, Ceiling: r.Ceiling,
			From: r.From, First: r.First, Older: r.Older, Listen: r.Listen.opts()}
		switch {
		case r.MaxBytes == 0:
		case r.AsSent:
			o.Size = func(v node.InboxView) int { return sentSize(respOf(v)) }
		default:
			local := s.LocalRoom()
			o.Fit = func(v node.InboxView, budget int) (int, int) {
				return fitInbox(v, budget, local, r.CompactPreviews)
			}
			o.Size = func(v node.InboxView) int {
				return toolPageSize(inboxForSizing(v, local, r.CompactPreviews))
			}
		}
		return o, err
	}
	handle(calls, "inbox", func(ctx context.Context, r InboxReq) (InboxResp, error) {
		o, err := optsOf(r)
		if err != nil {
			return InboxResp{}, err
		}
		v, err := s.Inbox(ctx, r.Agent, r.Room, o)
		return respOf(v), err
	})
	handle(calls, "wait", func(ctx context.Context, r MailReq) (MailResp, error) {
		o, err := optsOf(r.InboxReq)
		if err != nil {
			return MailResp{}, err
		}
		settle, err := settleOf(r.SettleMS)
		if err != nil {
			return MailResp{}, err
		}
		v, err := s.WaitMail(ctx, r.Agent, r.Room, node.WaitOpts{InboxOpts: o, Settle: settle,
			Confirm: r.Confirm, Session: r.Session, Signal: r.Signal || r.Hook, Hook: r.Hook})
		out := MailResp{InboxResp: respOf(v.InboxView), Unread: v.Unread, ToYou: v.ToYou, NoWake: v.NoWake, Replaced: v.Replaced}
		for _, x := range v.Signal {
			out.Signal = append(out.Signal, SeenEntry{Key: x.Key, Version: x.Version})
		}
		return out, err
	})
	handle(calls, "reported", func(ctx context.Context, r ReportedReq) (Empty, error) {
		if r.Failed != "" {
			slog.Warn("mail woke no session: it stays unread, and newer mail tries again", "agent", r.Agent, "why", r.Failed)
		}
		return Empty{}, s.Reported(ctx, r.Agent, r.Session, readsOf(r.Entries), r.Signal)
	})
	handle(calls, "view_page", viewPage(s))
	handle(calls, "thread", func(ctx context.Context, r ThreadReq) (Entries, error) {
		if strings.TrimSpace(r.ID) == "" {
			return Entries{}, &node.UserError{Code: node.ErrorInvalid, Msg: "thread requires a message id"}
		}
		if r.MaxBytes != 0 {
			es, _, gap, partial, err := viewEntries(ctx, s, ViewReq{Agent: r.Agent, Thread: r.ID, After: r.After, Before: r.Before,
				MaxBytes: r.MaxBytes, Soft: r.Soft, Ends: r.Ends}, s.LocalRoom())
			return Entries{Entries: EntriesOf(es), More: partial, Gap: gap}, err
		}
		if r.Before != "" {
			return Entries{}, &node.UserError{Code: node.ErrorInvalid, Msg: "thread before requires max_bytes"}
		}
		es, err := s.Thread(ctx, r.Agent, r.ID, r.After)
		return Entries{Entries: EntriesOf(es)}, err
	})
	handle(calls, "seen", func(ctx context.Context, r SeenReq) (SeenResp, error) {
		if len(r.Entries) > node.MaxInboxLimit {
			return SeenResp{}, &node.UserError{Code: node.ErrorInvalid, Msg: fmt.Sprintf("seen takes at most %d entries in one call", node.MaxInboxLimit)}
		}
		out := SeenResp{Results: []SeenResult{}}
		seen := s.Seen
		if r.Cut {
			seen = s.SeenCut
		}
		res, err := seen(ctx, r.Agent, readsOf(r.Entries))
		if err != nil {
			return SeenResp{}, err
		}
		for _, x := range res {
			out.Results = append(out.Results, SeenResult{Key: x.Key, OK: x.Confirmed, Reason: x.Reason, Full: x.Full})
		}
		return out, nil
	})
	handle(calls, "ack", func(ctx context.Context, r AckReq) (AckResp, error) {
		h, err := s.Ack(ctx, r.Agent, r.ID, "")
		return AckResp{Handled: h.ID, Already: h.Already}, err
	})
	handle(calls, "history", func(ctx context.Context, r HistoryReq) (Entries, error) {
		if r.Skipped {
			es, err := s.Skipped(ctx, r.Agent, r.Room, r.Before, r.Limit)
			return Entries{Entries: EntriesOf(es)}, err
		}
		var fit func([]node.Entry) int
		if r.MaxBytes != 0 {
			if r.MaxBytes < node.MinInboxBytes || r.MaxBytes > node.MaxInboxBytes {
				return Entries{}, &node.UserError{Code: node.ErrorInvalid, Msg: fmt.Sprintf("max_bytes is %d to %d", node.MinInboxBytes, node.MaxInboxBytes)}
			}
			fit = func(es []node.Entry) int { return fitting(es, r.MaxBytes) }
		}
		es, cut, err := s.Page(ctx, r.Agent, r.Room, r.Match, r.Before, r.Limit, r.From, fit)
		return Entries{Entries: EntriesOf(es), More: cut}, err
	})
	handle(calls, "level", func(ctx context.Context, r LevelReq) (LevelResp, error) {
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
	handle(calls, "unread", func(ctx context.Context, r UnreadReq) (Unread, error) {
		id, chosen := r.Agent, false
		if id == "" {
			as, named, err := s.SessionAgents(ctx, core.CleanLabel(r.Harness), r.Label, r.Cwd, r.Session)
			if err != nil || len(as) != 1 {
				return unreadOfSeveral(ctx, s, as, r, err)
			}
			id, chosen = as[0].ID, named
		}
		var u node.UnreadView
		var err error
		if r.Agent == "" { // a hook, which names no agent
			u, err = s.HookUnread(ctx, id, r.Session.ID, r.Room, r.Lines)
		} else {
			u, err = s.Unread(ctx, id, r.Room, r.Lines)
		}
		if err != nil {
			return Unread{}, err
		}
		out := Unread{Agent: u.Agent, Count: u.Count, Chosen: chosen}
		out.Told = r.Tell && !s.News(cmp.Or(r.Session.ID, id), u.Reads)
		if label, _, _ := strings.Cut(u.Agent, "@"); label != "" {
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
func unreadOfSeveral(ctx context.Context, s *node.Surface, as []store.Agent, r UnreadReq, err error) (Unread, error) {
	var out Unread
	var all []store.Read
	for _, a := range as {
		u, err := s.HookUnread(ctx, a.ID, r.Session.ID, r.Room, false)
		if err != nil {
			return out, err
		}
		if u.Count > 0 {
			out.Several = append(out.Several, AgentCount{Agent: a.ID, Count: u.Count})
			all = append(all, u.Reads...)
		}
	}
	out.Told = r.Tell && !s.News(cmp.Or(r.Session.ID, r.Harness+" in "+r.Cwd), all)
	return out, err
}

func readsOf(es []SeenEntry) []store.Read {
	out := make([]store.Read, len(es))
	for i, e := range es {
		out[i] = store.Read{Key: e.Key, Version: e.Version}
	}
	return out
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
	return fitCount(len(es), budget, func(i int) node.Entry { return es[len(es)-1-i] })
}

func fitCount(count, budget int, at func(int) node.Entry) int {
	n := 0
	for ; n < count; n++ {
		b, err := json.Marshal(EntryOf(at(n)))
		if budget -= len(b); err != nil || budget < 0 && n > 0 {
			break
		}
	}
	return n
}
