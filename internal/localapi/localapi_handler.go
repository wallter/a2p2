package localapi

// Handler serves the local API over s: the mux, and one handle per call.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// AfterConfirmation distinguishes a committed receipt from a refusal
// reading what follows it, for both combined and separate daemon calls.
func AfterConfirmation(n int, msg string) string {
	if n <= 0 {
		return msg
	}
	return fmt.Sprintf("%d confirmed from the previous page. %s", n, msg)
}

// ParseRecipients distinguishes an omitted audience from an empty one.
// Only omission may select the room, parent author or thread participants.
func ParseRecipients(raw json.RawMessage) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	var to []string
	if err := json.Unmarshal(raw, &to); err != nil {
		return nil, errors.New("to must be an array of recipient strings")
	}
	if len(to) == 0 {
		return nil, errors.New("to needs at least one recipient")
	}
	for _, recipient := range to {
		if strings.TrimSpace(recipient) == "" {
			return nil, errors.New("to entries must be nonblank recipient strings")
		}
	}
	return to, nil
}

// Handler serves the local API over s.
func Handler(s *node.Surface, info Info) http.Handler {
	mux := &route{http.NewServeMux(), s.MarkActive}
	if info.Uses == nil {
		info.Uses = &PersonUses{}
	}
	handle(mux, "register", func(ctx context.Context, r RegisterReq) (RegisterResp, error) {
		a, err := s.Register(ctx, r.Harness, r.Label, r.Cwd)
		if err == nil && r.Unattended != "" && a.Label == node.HumanLabel {
			// The record of a2p2 --person: the person's identity taken
			// where no person was seen typing. Status counts it.
			command := core.CleanLabel(r.Unattended)
			info.Uses.add(command, time.Now())
			slog.Warn("acting as the person with --person, away from a terminal or in an agent's shell", "command", command, "agent", a.ID)
		}
		out := RegisterResp{Agent: a}
		if err == nil && r.WithFeatures {
			out.Features = features()
		}
		return out, err
	})
	// Preserve field presence when decoding. A missing text must not
	// withdraw a message and an empty audience must not broadcast it.
	type incomingSend struct {
		SendReq
		Text *string         `json:"text"`
		To   json.RawMessage `json:"to"`
	}
	handle(mux, "send", func(ctx context.Context, r incomingSend) (any, error) {
		if r.Text == nil {
			return nil, userErr(`send requires a text string. To withdraw a message, include its id in replaces and set text to ""`)
		}
		to, err := ParseRecipients(r.To)
		if err != nil {
			return nil, userErr(err.Error())
		}
		in := node.SendInput{Agent: r.Agent, Room: r.Room, Text: *r.Text, To: to, ReplyTo: r.ReplyTo,
			AskHandled: r.AskHandled, Replaces: r.Replaces, Choices: r.Choices, Thread: r.Thread, ReplyVersion: r.ReplyVersion,
			ClientRef: r.ClientRef}
		if len(r.Files) > 0 {
			f, err := s.SendFiles(ctx, in, r.Files)
			if err != nil {
				return nil, err
			}
			out := SendFilesOf(f)
			if len(f.To) > 0 {
				out.To = s.AgentIDs(ctx, f.To)
				if len(f.NotRegistered) > 0 {
					out.NotRegistered = s.AgentIDs(ctx, f.NotRegistered)
				}
				out.Quiet = quietMachinesOf(f.To, out.To, f.Quiet)
			}
			return out, nil
		}
		m, err := s.Send(ctx, in)
		if err == nil && r.ReplyTo != "" && m.ReplyVersion != "" {
			// the version the reply answered, read when it was written: a
			// newer question arriving after it stays a question
			s.Answered(ctx, r.Agent, r.ReplyTo, m.ReplyVersion)
		}
		out := SendResp{ID: m.ID, Message: m.Message, Room: m.Room, RoomLabel: m.Label, ToOmitted: m.ToOmitted,
			OnlyMachine: m.OnlyMachine, Already: m.Already}
		if out.Message == "" {
			out.Message = out.ID // a new message's id is the message's
		}
		if err != nil || len(m.To) == 0 {
			return out, err
		}
		out.To = s.AgentIDs(ctx, m.To) // a shared short id in full; never fails a committed send
		if len(m.NotRegistered) > 0 {
			out.NotRegistered = s.AgentIDs(ctx, m.NotRegistered)
		}
		out.Quiet = quietMachinesOf(m.To, out.To, m.Quiet)
		return out, nil
	})
	// fetch is an agent's request for one file's bytes, copied for it
	// under the daemon's home and never opened (PROTOCOL 10.6).
	handle(mux, "fetch", func(ctx context.Context, r FetchReq) (FetchResp, error) {
		if r.WaitMS < 0 || r.WaitMS > core.MaxFetchWaitMS {
			return FetchResp{}, userErr("wait_ms is 0 to 120000")
		}
		res, err := s.Fetch(ctx, r.Agent, r.Room, r.SHA384, r.Message, time.Duration(r.WaitMS)*time.Millisecond)
		return FetchOf(res), err
	})
	// room/files is a person's setting for a room's files: off, carry or
	// keep. Like net, no agent tool or hook calls it.
	handle(mux, "room/files", func(ctx context.Context, r RoomFilesReq) (RoomFiles, error) {
		if r.Ask != nil {
			if r.Mode != "" {
				return RoomFiles{}, &node.UserError{Code: node.ErrorInvalid, Msg: "set mode or ask, not both at once"}
			}
			v, err := s.AskBeforeFiles(ctx, r.Room, *r.Ask)
			return RoomFilesOf(v), err
		}
		v, err := s.RoomFiles(ctx, r.Room, r.Mode)
		return RoomFilesOf(v), err
	})
	respOf := func(v node.InboxView) InboxResp {
		out := InboxResp{Entries: entriesOf(v.Entries), Waiting: make([]Wait, node.Streams(v.Waiting)), More: v.More, Earlier: v.Earlier, EarlierRooms: earlierRoomsOf(v.EarlierRooms), Levels: roomLevelsOf(v.LevelsSet), ThreadNew: v.ThreadNew, ThreadHead: v.ThreadHead, OtherNew: v.OtherNew, OtherHead: v.OtherHead, ThreadEntries: entriesOf(v.ThreadEntries)}
		return out
	}
	inboxOpts := func(r InboxReq) node.InboxOpts {
		o := node.InboxOpts{Limit: r.Limit, MaxBytes: r.MaxBytes, Level: r.Level, Ceiling: r.Ceiling,
			After: r.After, From: r.From, First: r.First, Thread: r.Thread, ThreadAfter: r.ThreadAfter, OtherAfter: r.OtherAfter, Mark: r.WaitMark}
		if r.MaxBytes != 0 {
			local := s.LocalRoom()
			o.Size = func(v node.InboxView) int {
				return ToolInboxSize(entriesOf(v.Entries), node.Streams(v.Waiting), v.More, roomLevelsOf(v.LevelsSet), local)
			}
		}
		return o
	}
	inbox := func(ctx context.Context, r InboxReq) (InboxResp, error) {
		wait, err := waitOf(r.WaitMS)
		if err != nil {
			return InboxResp{}, err
		}
		o := inboxOpts(r)
		o.Wait = wait
		v, err := s.Inbox(ctx, r.Agent, r.Room, o)
		return respOf(v), err
	}
	// Standalone filtered reads use inbox_wait so pre-D117 daemons
	// refuse them with 404. Those daemons ignore seen.next entirely.
	handle(mux, "inbox", func(ctx context.Context, r InboxReq) (InboxResp, error) {
		if r.WaitMark || r.SignalOnly || r.GroupMS != 0 {
			return InboxResp{}, &node.UserError{Code: node.ErrorInvalid, Msg: "wait_mark, signal_only and group_ms require inbox_mark"}
		}
		if r.Filtered() {
			return InboxResp{}, &node.UserError{Code: node.ErrorInvalid, Msg: "after, from, first and thread go to inbox_wait"}
		}
		return inbox(ctx, r)
	})
	handle(mux, "inbox_wait", func(ctx context.Context, r InboxReq) (InboxResp, error) {
		if r.WaitMark || r.SignalOnly || r.GroupMS != 0 {
			return InboxResp{}, &node.UserError{Code: node.ErrorInvalid, Msg: "wait_mark, signal_only and group_ms require inbox_mark"}
		}
		return inbox(ctx, r)
	})
	// A marked wait (D118) has a route of its own, so that a daemon that
	// predates it refuses with 404 and never ignores the mark.
	handle(mux, "inbox_mark", func(ctx context.Context, r InboxReq) (MarkResp, error) {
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
		o := node.InboxOpts{Limit: r.Limit, Wait: wait, MaxBytes: r.MaxBytes, Level: r.Level, Ceiling: r.Ceiling, After: r.After,
			From: r.From, First: r.First, Thread: r.Thread, ThreadAfter: r.ThreadAfter, OtherAfter: r.OtherAfter, Mark: true, SignalOnly: r.SignalOnly, Group: time.Duration(r.GroupMS) * time.Millisecond}
		v, err := s.Inbox(ctx, r.Agent, r.Room, o)
		out := MarkResp{Unread: v.Unread, Mark: v.Mark, SignalOnly: r.SignalOnly, Batch: v.Batch, Overlap: v.Overlap}
		if v.Newest != nil {
			n := entriesOf([]node.Entry{*v.Newest})
			out.Newest = &n[0]
		}
		return out, err
	})
	handle(mux, "inbox_mark_commit", func(ctx context.Context, r MarkCommitReq) (MarkCommitResp, error) {
		ok, err := s.CommitMark(r.Agent, r.Mark)
		return MarkCommitResp{Unconfirmed: !ok}, err
	})
	handle(mux, "view_page", viewPage(s))
	handle(mux, "thread", func(ctx context.Context, r ThreadReq) (Entries, error) {
		es, err := s.Thread(ctx, r.Agent, r.ID, r.After)
		return Entries{entriesOf(es)}, err
	})
	handle(mux, "seen", func(ctx context.Context, r SeenReq) (SeenResp, error) {
		if q := r.Next; q != nil {
			if q.Agent != r.Agent || q.WaitMS != 0 || q.Level != "" || q.WaitMark || q.SignalOnly || q.GroupMS != 0 || q.After != "" || q.Thread != "" || q.ThreadAfter != "" || q.OtherAfter != "" {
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
				// Seen already committed, even if the next room or page was refused.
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
			out.Results = append(out.Results, SeenResult{Key: x.Key, OK: x.Confirmed})
		}
		return out, nil
	})
	allowRoutes(mux, s)
	handle(mux, "ack", func(ctx context.Context, r AckReq) (AckResp, error) {
		h, err := s.Ack(ctx, r.Agent, r.ID, "")
		return AckResp{Handled: h.ID, Already: h.Already}, err
	})
	handle(mux, "history", func(ctx context.Context, r HistoryReq) (Entries, error) {
		if r.Skipped {
			es, err := s.Skipped(ctx, r.Agent, r.Room, r.Before, r.Limit)
			return Entries{entriesOf(es)}, err
		}
		if r.Match != "" {
			es, err := s.Search(ctx, r.Agent, r.Room, r.Match, r.Before, r.Limit)
			return Entries{entriesOf(es)}, err
		}
		es, err := s.History(ctx, r.Agent, r.Room, r.Before, r.Limit)
		return Entries{entriesOf(es)}, err
	})
	handle(mux, "level", func(ctx context.Context, r LevelReq) (LevelResp, error) {
		ls, err := s.Levels(ctx, r.Agent, r.Room, r.Level)
		out := LevelResp{Levels: roomLevelsOf(ls)}
		if out.Levels == nil {
			out.Levels = []RoomLevel{}
		}
		return out, err
	})
	handle(mux, "trace", func(ctx context.Context, r IDReq) (TraceResp, error) {
		t, err := s.Trace(ctx, r.ID)
		return TraceOf(t), err
	})
	handle(mux, "alerts", func(ctx context.Context, r WaitReq) (AlertsResp, error) {
		wait, err := waitOf(r.WaitMS)
		if err != nil {
			return AlertsResp{}, err
		}
		as, err := s.Alerts(ctx, wait)
		out := AlertsResp{Alerts: []Alert{}}
		for _, a := range as {
			out.Alerts = append(out.Alerts, AlertOf(a))
		}
		return out, err
	})
	handle(mux, "requests", func(ctx context.Context, _ Empty) (RequestsResp, error) {
		qs, err := s.Waiting(ctx)
		out := RequestsResp{Requests: []Request{}}
		for _, q := range qs {
			out.Requests = append(out.Requests, RequestOf(q))
		}
		return out, err
	})
	handle(mux, "confirm", func(ctx context.Context, r ConfirmReq) (ConfirmResp, error) {
		c, err := s.Confirm(ctx, r.ID, r.Approve, r.NotCaughtUpOK, r.Terms, r.Text)
		return ConfirmResp{ID: c.ID, State: c.State, Reason: c.Reason, Effect: c.Effect}, err
	})
	handle(mux, "room/create", func(ctx context.Context, r RoomReq) (Room, error) {
		info, err := s.CreateRoom(ctx, r.Room)
		return RoomOf(info), err
	})
	handle(mux, "room/invite", func(ctx context.Context, r InviteReq) (InviteResp, error) {
		invite, made := s.InviteMaking, false
		if !r.Make {
			invite = func(ctx context.Context, room, role string, history bool) (node.Invitation, bool, error) {
				inv, err := s.Invite(ctx, room, role, history)
				return inv, false, err
			}
		}
		inv, made, err := invite(ctx, r.Room, r.Role, r.History)
		return InviteResp{Token: inv.Token, Expires: Time(inv.Expires), Room: inv.Room, Made: made}, err
	})
	handle(mux, "room/join", func(ctx context.Context, r JoinReq) (PreviewResp, error) {
		p, err := s.JoinPreview(ctx, r.Token)
		var ref *node.JoinRefused
		if errors.As(err, &ref) {
			code := node.ErrorInvalid
			if ref.Code == node.CodeRateLimited {
				code = node.ErrorRateLimited
			}
			err = &node.UserError{Msg: ref.Error(), Code: code}
		}
		return PreviewOf(p), err
	})
	handle(mux, "room/join/accept", func(ctx context.Context, r AcceptReq) (AcceptResp, error) {
		wait, err := waitOf(r.WaitMS)
		if err != nil {
			return AcceptResp{}, err
		}
		o, err := s.JoinAccept(ctx, r.Token, r.Preview, wait)
		var ref *node.JoinRefused
		if errors.As(err, &ref) {
			return AcceptResp{State: node.JoinStateRefused, Reason: ref.Code}, nil
		}
		return AcceptResp{State: o.State, Room: o.Room, Reason: o.Reason, Role: o.Role, Note: o.Note}, err
	})
	change := func(fn func(context.Context, string, string) (store.Request, error)) func(context.Context, MemberReq) (ChangeResp, error) {
		return func(ctx context.Context, r MemberReq) (ChangeResp, error) {
			q, err := fn(ctx, r.Room, r.Node)
			if err != nil {
				return ChangeResp{}, err
			}
			v, err := s.Describe(ctx, q)
			return ChangeResp{Request: q.ID, Terms: RequestOf(v)}, err
		}
	}
	handle(mux, "room/admin", change(s.Admin))
	handle(mux, "room/remove", change(s.Remove))
	handle(mux, "room/leave", func(ctx context.Context, r RoomReq) (Empty, error) {
		return Empty{}, s.Leave(ctx, r.Room)
	})
	handle(mux, "room/list", func(ctx context.Context, r RoomListReq) (RoomsResp, error) {
		rs, err := s.RoomList(ctx, r.Room)
		if err != nil {
			return RoomsResp{}, err
		}
		out := roomsOf(rs)
		shared, err := s.SharedIDs(ctx)
		for i := range out {
			for k := range out[i].Members {
				out[i].Members[k].IDShared = shared[out[i].Members[k].Node]
			}
		}
		return RoomsResp{out}, err
	})
	handle(mux, "identity", func(ctx context.Context, r IdentityReq) (IdentityResp, error) {
		var out IdentityResp
		var err error
		switch {
		case r.Label != "" && r.Agent != "":
			return IdentityResp{}, userErr("identity takes agent or label, not both")
		case r.Label != "":
			out.AgentIdentity, err = s.IdentityByLabel(ctx, r.Label)
		default:
			out.AgentIdentity, err = s.Identity(ctx, r.Agent)
		}
		if err != nil {
			return IdentityResp{}, err
		}
		out.Version = info.Version
		return out, nil
	})
	handle(mux, "unread", func(ctx context.Context, r UnreadReq) (Unread, error) {
		id := r.Agent
		if id == "" {
			a, ok, err := s.AgentFor(ctx, core.CleanLabel(r.Harness), r.Label, r.Cwd)
			if err != nil || !ok {
				return Unread{FromHere: []string{}}, err
			}
			id = a.ID
		}
		u, err := s.Unread(ctx, id, r.Room, r.Lines)
		out := Unread{Agent: u.Agent, Count: u.Count, FileDecisions: u.FileDecisions,
			From: u.From, FromHere: append([]string{}, u.FromHere...)}
		for _, c := range u.Rooms {
			out.Rooms = append(out.Rooms, RoomCount{Room: c.Room, Label: c.Label, Count: c.Count})
		}
		for _, f := range u.First {
			out.First = append(out.First, FirstLine{ID: f.ID, Room: f.Room, From: f.From, ChangedBy: f.ChangedBy, Edited: f.Edited, FromThisMachine: f.Here, IDShared: f.IDShared, IDsFull: f.IDsFull, Line: f.Line})
		}
		return out, err
	})
	handleAgentStatus(mux, s)
	handle(mux, "status", func(ctx context.Context, r StatusReq) (any, error) {
		if r.OpenFiles && (r.Brief || r.PeersOnly || r.LocalAgent != "") {
			return nil, userErr("open_files requires full status")
		}
		if r.PeersOnly {
			if r.Brief || r.LocalAgent != "" {
				return nil, userErr("choose only one of peers_only, brief or local_agent")
			}
			st, err := s.PeerStatus(ctx)
			if err != nil {
				return nil, err
			}
			out := StatusOf(st, nil, Info{})
			return map[string]any{"node": out.Node, "name": out.Name, "local": out.Local, "id_shared": out.IDShared,
				"rooms": out.Rooms, "agents": out.Agents, "agents_omitted": st.AgentsOmitted, "peers": out.Peers,
				"network": Network{State: out.Network.State}, "quarantined": out.Quarantined}, nil
		}
		if r.LocalAgent != "" {
			if r.Brief {
				return nil, userErr("choose brief or local_agent")
			}
			a, err := s.LocalAgent(ctx, r.LocalAgent)
			if err != nil {
				return nil, err
			}
			agents := []store.Agent{}
			if a != nil {
				agents = append(agents, *a)
			}
			return struct {
				Agents []store.Agent `json:"agents"`
			}{agents}, nil
		}
		if r.Brief {
			return BriefStatus{Node: s.MachineID(), Local: s.LocalRoom(), Features: features()}, nil
		}
		st, err := s.Status(ctx)
		out := StatusOf(st, s.Addrs(), info)
		out.Unattended = info.Uses.get()
		if err == nil && r.OpenFiles {
			out.OpenFiles = openFiles()
		}
		return out, err
	})
	// net records a person's networking decision, with the authority of
	// confirm: the CLI asks for it at a terminal and no agent tool or hook
	// calls it. That keeps it out of the agents' tools and recorded; it
	// does not prove that a person made it, since any program running as
	// this user can call this socket.
	handle(mux, "net", func(ctx context.Context, r NetReq) (NetResp, error) {
		n, err := s.SetNetwork(ctx, node.Network{State: r.State, Listen: r.Listen})
		return NetResp{Network: NetworkOf(n)}, err
	})
	// net/check tries every member's addresses now and asks those reached
	// to dial back (a2p2 net check); it dials nothing while networking is
	// off and decides nothing.
	handle(mux, "net/check", func(ctx context.Context, _ Empty) (node.NetCheck, error) {
		return s.NetCheck(ctx)
	})
	handle(mux, "ui", func(ctx context.Context, _ Empty) (UIResp, error) {
		if info.UIURL == nil {
			if info.UIFault != "" {
				return UIResp{}, &node.UserError{Code: node.ErrorNotFound, Msg: "the page could not be opened: " + info.UIFault}
			}
			return UIResp{}, userErr("this daemon serves no page")
		}
		return UIResp{URL: info.UIURL()}, nil
	})
	stop := func(ctx context.Context, _ Empty) (Empty, error) {
		if info.Stop != nil {
			go info.Stop()
		}
		return Empty{}, nil
	}
	handle(mux, "stop", stop)
	serveVersions(mux.ServeMux, info.Version)
	return mux.ServeMux
}

// quietMachinesOf converts node.QuietMachine entries into API QuietMachine
// entries using the machine IDs as rendered in toIDs.
func quietMachinesOf(to []core.Addressee, toIDs []string, quiet []node.QuietMachine) []QuietMachine {
	var out []QuietMachine
	for _, q := range quiet {
		i := slices.IndexFunc(to, func(a core.Addressee) bool { return a.Node == q.Node })
		if i < 0 || i >= len(toIDs) {
			continue
		}
		_, id, _ := strings.Cut(toIDs[i], "@")
		out = append(out, QuietMachine{Machine: id, LastHeard: Time(q.LastHeard)})
	}
	return out
}
