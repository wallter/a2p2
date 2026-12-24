package localapi

import (
	"context"
	"slices"

	"github.com/wallter/a2p2/internal/core"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func (p *InboxResp) SeenEntries() []SeenEntry {
	page := make([]SeenEntry, len(p.Entries))
	for i := range p.Entries {
		e := &p.Entries[i]
		page[i] = SeenEntry{Key: e.Key, Version: e.Version}
	}
	return page
}

func EntryOf(e node.Entry) Entry {
	out := Entry{Key: e.Key, Version: e.Version, Edited: e.Edited, Kind: e.Kind, ID: e.ID, Room: e.Room, RoomLabel: e.RoomLabel,
		From: e.From, FromNode: e.FromNode, ChangedBy: e.ChangedBy, FromThisMachine: e.Here, IDShared: e.IDShared, AuthorRemoved: e.AuthorRemoved, Parent: e.Parent, Thread: e.Thread,
		ParentState: e.ParentState, ParentLine: e.ParentLine, IDsFull: e.IDsFull, OnlyYou: e.OnlyYou, Late: e.Late, Created: Time(e.Created), Text: e.Text, TextCut: e.TextCut, Choices: e.Choices,
		AskHandled: e.AskHandled, Skipped: e.Skipped, FilesPending: e.FilesPending, FilesNote: e.FilesNote,
		Request: e.Request, State: e.RequestState, Reason: e.RequestReason}
	if e.ToIDs != nil {
		out.To = append(out.To, e.ToIDs...)
	} else {
		for _, a := range e.To {
			out.To = append(out.To, node.AgentID(a))
		}
	}
	for _, f := range e.Files {
		out.Files = append(out.Files, EntryFile{SHA384: f.SHA384, Name: f.Name, Size: f.Size, State: f.State})
	}
	return out
}

func FetchOf(r node.FetchResult) FetchResp {
	out := FetchResp{State: r.State, Message: r.Message, Name: r.Name, Path: r.Path, Size: r.Size,
		Have: r.Have, From: r.From, FromShared: r.FromShared, Reason: r.Reason, Holders: r.Holders}
	return out
}

func (r FetchResp) Advice() string {
	switch r.State {
	case node.FetchFetching:
		return "Download in progress. Fetch again later for the path."
	case node.FetchPartial:
		return "Only part of the file is here. Fetch again later."
	case node.FetchComing:
		return "Waiting for a copy. Fetch again later."
	case node.FetchUnavailable:
		return "No copy available now. Check with the sender."
	case node.FetchGone:
		if r.Reason == "withdrawn" || r.Reason == "expired" {
			return "The message no longer offers this file. Stop retrying."
		}
		return "Check the latest message before fetching again."
	case node.FetchTooLarge:
		return "Check the room and machine file budgets."
	}
	return ""
}

func RoomFilesOf(v node.RoomFilesView) RoomFiles {
	return RoomFiles{Mode: v.Mode, Held: v.Held, Budget: v.Budget, Ask: v.Ask}
}

// SendRespOf is the answer to a text send, with its recipients as agent ids.
func SendRespOf(ctx context.Context, s *node.Surface, m node.Sent) SendResp {
	out := SendResp{ID: m.ID, Message: m.Message, Room: m.Room, RoomLabel: m.Label, ToOmitted: m.ToOmitted,
		OnlyMachine: m.OnlyMachine, Already: m.Already}
	if out.Message == "" {
		out.Message = out.ID
	}
	if len(m.To) == 0 {
		return out
	}
	out.To = s.AgentIDs(ctx, m.To)
	if len(m.NotRegistered) > 0 {
		out.NotRegistered = s.AgentIDs(ctx, m.NotRegistered)
	}
	if len(m.NotSeen) > 0 {
		out.NotSeen = s.AgentIDs(ctx, m.NotSeen)
	}
	out.Quiet = quietMachinesOf(m.To, out.To, m.Quiet)
	out.IdleHere = idleAgentsOf(m.To, out.To, s.IdleHere(ctx, m.To))
	return out
}

// SendFilesRespOf is the answer to a send with files.
func SendFilesRespOf(ctx context.Context, s *node.Surface, f node.FileSent) SendFilesResp {
	out := SendFilesResp{Request: f.Request, State: f.State, Message: f.Message, RoomLabel: f.Label,
		ToOmitted: f.ToOmitted, OnlyMachine: f.OnlyMachine}
	if len(f.To) == 0 {
		return out
	}
	out.To = s.AgentIDs(ctx, f.To)
	if len(f.NotRegistered) > 0 {
		out.NotRegistered = s.AgentIDs(ctx, f.NotRegistered)
	}
	if len(f.NotSeen) > 0 {
		out.NotSeen = s.AgentIDs(ctx, f.NotSeen)
	}
	out.Quiet = quietMachinesOf(f.To, out.To, f.Quiet)
	if f.State == node.RequestSent && f.Replaces == "" {
		out.IdleHere = idleAgentsOf(f.To, out.To, s.IdleHere(ctx, f.To))
	}
	return out
}

// idleAgentsOf names each idle agent as the answer's to does.
func idleAgentsOf(to []core.Addressee, toIDs []string, idle []node.IdleAgent) []IdleAgent {
	var out []IdleAgent
	for _, a := range idle {
		if i := slices.Index(to, a.To); i >= 0 && i < len(toIDs) {
			out = append(out, IdleAgent{Agent: toIDs[i], LastActive: Time(a.LastActive), IdleDays: a.Days})
		}
	}
	return out
}

func roomLevelsOf(ls []node.RoomLevel) []RoomLevel {
	if ls == nil {
		return nil
	}
	out := make([]RoomLevel, 0, len(ls))
	for _, l := range ls {
		out = append(out, RoomLevel{Room: l.Room, RoomLabel: l.Label, Level: l.Level})
	}
	return out
}

func earlierRoomsOf(rs []node.EarlierRoom) []EarlierRoom {
	if rs == nil {
		return nil
	}
	out := make([]EarlierRoom, 0, len(rs))
	for _, r := range rs {
		out = append(out, EarlierRoom{Label: r.Label, Select: r.Select, Count: r.Count})
	}
	return out
}

func entriesOf(es []node.Entry) []Entry {
	out := make([]Entry, 0, len(es))
	for _, e := range es {
		out = append(out, EntryOf(e))
	}
	return out
}

func RoomOf(r node.RoomInfo) Room {
	out := Room{ID: r.ID, Label: r.Label, Members: []Member{}, Admins: append([]string{}, r.Admins...), Pending: []Change{},
		NoEffect: []NoEffect{}, Forks: []Fork{}, Limits: append([]string{}, r.Limits...), Waiting: len(r.Requests),
		MayBeRemoved: r.MayBeRemoved, Note: r.Note, Quiet: r.Quiet}
	for _, m := range r.Members {
		out.Members = append(out.Members, Member{Node: m.Node, Name: m.Name, Admin: m.Admin})
	}
	for _, c := range r.Pending {
		out.Pending = append(out.Pending, Change{Kind: c.Kind, Author: c.Author, Target: c.Target, State: c.State, Reason: c.Reason})
	}
	for _, c := range r.NoEffect {
		out.NoEffect = append(out.NoEffect, NoEffect{Entry: c.Entry, Reason: c.Reason})
	}
	out.MoreConflicts = r.MoreConflicts
	for _, f := range r.Conflicts {
		out.Conflicts = append(out.Conflicts, RecordConflict{Author: f.Author, Epoch: f.Epoch, Seq: f.Seq, Refused: f.Refused, Held: f.Held, ObservedMS: f.At.UnixMilli()})
	}
	for _, f := range r.Forks {
		out.Forks = append(out.Forks, Fork{Author: f.Author, Seq: f.Seq, Open: f.Open})
	}
	return out
}

func roomsOf(rs []node.RoomInfo) []Room {
	out := make([]Room, 0, len(rs))
	for _, r := range rs {
		out = append(out, RoomOf(r))
	}
	return out
}

func RequestOf(q node.RequestView) Request {
	out := Request{ID: q.ID, Kind: q.Kind, Action: q.Action, Room: q.Room, RoomLabel: q.RoomLabel, Node: q.Machine,
		Fingerprint: q.Fingerprint, Name: q.Name, NameFrom: q.NameFrom,
		Created: Time(q.Created), Deadline: Time(q.Deadline), Text: q.Text, Warning: q.Warning}
	if s := q.Send; s != nil {
		out.Agent, out.To, out.ReplyTo, out.TextLine, out.Terms = s.Agent, s.To, s.Parent, s.TextLine, s.Terms
		out.ReplyAuthor, out.Body = s.ParentAuthor, s.Body
		if s.Everyone {
			out.To, out.Members = []string{node.Everyone}, s.Members
		}
		if s.Replaces != "" {
			out.Replaces = &Replaced{ID: s.Replaces, Version: s.Base, Line: s.ReplacesLine}
		}
		for _, f := range s.Files {
			out.Files = append(out.Files, RequestFile{Path: f.Path, Name: f.Name, Size: f.Size, SHA384: f.SHA384, Kept: f.Kept, Links: f.Links})
		}
	}
	return out
}

func NetworkOf(n node.Network) Network {
	return Network{State: n.State, Listen: n.Listen, Request: n.Request, IPv4Only: n.IPv4Only}
}

func AlertOf(a node.Alert) Alert {
	return Alert{Kind: a.Kind, ID: a.ID, Room: a.Room, Text: a.Text, Since: Time(a.Since), Node: a.Node}
}

func TraceOf(t node.TraceView) TraceResp {
	out := TraceResp{ID: t.ID, Room: t.Room, Saved: t.Saved, Reason: t.Reason, Copies: []Copy{}, Handled: []Handled{},
		From: t.From, FromThisMachine: t.Here, IDShared: t.IDShared, ConflictingIDs: t.ConflictingIDs}
	for _, c := range t.Copies {
		out.Copies = append(out.Copies, Copy{Node: c.Node, At: Time(c.At), Member: c.Member, IDShared: c.IDShared})
	}
	for _, h := range t.Handled {
		out.Handled = append(out.Handled, Handled{Agent: h.Agent, FromThisMachine: h.Here, IDShared: h.IDShared, At: Time(h.At)})
	}
	for _, r := range t.To {
		rc := Recipient{Agent: r.Agent, FromThisMachine: r.Here, IDShared: r.IDShared}
		if r.Here {
			known, read := r.Known, r.Read
			rc.Known, rc.Read, rc.EditRead = &known, &read, r.EditRead
		}
		out.To = append(out.To, rc)
	}
	for _, f := range t.Files {
		tf := TraceFile{SHA384: f.SHA384, Name: f.Name, Size: f.Size, State: f.State, Holders: append([]Holder{}, f.Holders...)}
		out.Files = append(out.Files, tf)
	}
	return out
}

func PreviewOf(p node.Preview) PreviewResp {
	return PreviewResp{Room: JoinRoom{ID: p.Room, Label: p.Label}, Role: p.Role,
		History: p.History, Member: p.Member, Admin: p.Admin, Expires: Time(p.Expires), Preview: p.ID}
}

func features() []string {
	return []string{FeatureSendClientRef, FeatureInboxFilters, FeatureWaitMark, FeatureSeenNext, FeatureGroupWake, FeatureInboxNotFirst, FeatureInboxNotFrom, FeatureReplyAll, FeatureSeenShort, FeatureInboxSnapshot, FeatureInboxRooms, FeatureDefaultLevel, FeatureThreadMaxBytes, FeatureThreadEnds}
}

func StatusOf(st node.StatusView, listen []string, info Info) Status {
	out := Status{Node: st.Node, Name: st.Name, Human: st.Human, Local: st.Local, IDShared: st.Shared[st.Node], Rooms: roomsOf(st.Rooms),
		Agents: st.Agents, Peers: []Peer{}, Listen: listen, Version: info.Version, PID: info.PID, Features: features(),
		Network: statusNetwork(st), Waiting: st.Waiting, Levels: st.Levels, Reach: st.Reach}
	if out.Levels == nil {
		out.Levels = []store.AgentLevel{}
	}
	for _, a := range st.Allowances {
		out.Permissions = append(out.Permissions, PermissionOf(a))
	}
	out.Files = FilesUsage{Held: st.Files.Held, Budget: st.Files.Budget, Unknown: st.Files.Unknown, UnknownBytes: st.Files.UnknownBytes}
	out.UIFault = info.UIFault
	for _, j := range st.Joining {
		out.Joining = append(out.Joining, Joining{Room: j.Room, RoomLabel: j.Label, Since: Time(j.Created)})
	}
	for _, q := range st.Quarantined {
		out.Quarantined = append(out.Quarantined, Quarantined{ID: q.Room, Label: q.Label, Reason: q.Reason})
	}
	for i := range out.Rooms {
		for k := range out.Rooms[i].Members {
			out.Rooms[i].Members[k].IDShared = st.Shared[out.Rooms[i].Members[k].Node]
		}
		for _, w := range st.Writers[out.Rooms[i].ID] {
			out.Rooms[i].Agents = append(out.Rooms[i].Agents, writerOf(w))
		}
		if f, ok := st.RoomFiles[out.Rooms[i].ID]; ok {
			rf := RoomFilesOf(f)
			out.Rooms[i].Files = &rf
		}
		out.Rooms[i].RecordForks = st.RecordForks[out.Rooms[i].ID]
	}
	if out.Listen == nil {
		out.Listen = []string{}
	}
	if out.Agents == nil {
		out.Agents = []store.Agent{}
	}
	for _, p := range st.Peers {
		out.Peers = append(out.Peers, Peer{Node: p.Node, Name: p.Name, IDShared: st.Shared[p.Node], Addrs: p.Addrs, Held: p.Held, Mismatches: p.Mismatches, LastHeard: Time(p.LastHeard), Joined: Time(p.Joined),
			WaitsConfirm: p.WaitsConfirm})
	}
	return out
}

func statusNetwork(st node.StatusView) Network {
	n := NetworkOf(st.Network)
	switch {
	case st.Decided.State != "" && st.Decided.Request != st.Network.Request:
		n = NetworkOf(st.Decided)
		n.Applied, n.Reason = st.Network.State, "being applied"
	case st.Fault != "" && st.Network.State == node.NetworkOn:
		n.Applied, n.Reason = node.NetworkOutbound, st.Fault
	}
	return n
}

func writerOf(w node.WriterView) Writer {
	return Writer{Agent: w.Agent, LastSeen: Time(w.Last), Listening: w.Listening, Inactive: w.Inactive}
}
