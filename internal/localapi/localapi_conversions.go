package localapi

// The *Of functions render node's values as the API's answers.

import (
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// EntryOf renders a node entry (PROTOCOL section 7, Entry).
func EntryOf(e node.Entry) Entry {
	out := Entry{Key: e.Key, Version: e.Version, Edited: e.Edited, Kind: e.Kind, ID: e.ID, Room: e.Room, RoomLabel: e.RoomLabel,
		From: e.From, FromNode: e.FromNode, ChangedBy: e.ChangedBy, FromThisMachine: e.Here, RelayedBy: e.Relay, IDShared: e.IDShared, AuthorRemoved: e.AuthorRemoved, Parent: e.Parent, Thread: e.Thread,
		ParentState: e.ParentState, ParentLine: e.ParentLine, IDsFull: e.IDsFull, Late: e.Late, Created: Time(e.Created), Text: e.Text, TextCut: e.TextCut, Choices: e.Choices,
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
		out.Files = append(out.Files, EntryFile{SHA384: f.SHA384, Name: f.Name, Size: f.Size, Type: f.Type, State: f.State})
	}
	return out
}

// FetchOf renders a fetch's answer.
func FetchOf(r node.FetchResult) FetchResp {
	out := FetchResp{State: r.State, Room: r.Room, Message: r.Message, Name: r.Name, Path: r.Path, Size: r.Size,
		Have: r.Have, From: r.From, Reason: r.Reason}
	for _, h := range r.Holders {
		out.Holders = append(out.Holders, Holder{Node: h.Node, At: h.At, Answer: h.Answer})
	}
	return out
}

// RoomFilesOf renders a room's files setting.
func RoomFilesOf(v node.RoomFilesView) RoomFiles {
	return RoomFiles{Room: v.Room, Mode: v.Mode, Held: v.Held, Budget: v.Budget, Ask: v.Ask}
}

// SendFilesOf renders the answer to a send with files.
func SendFilesOf(r node.FileSent) SendFilesResp {
	return SendFilesResp{Request: r.Request, State: r.State, Message: r.Message}
}

// roomLevelsOf is ls as the API gives them; nil for none.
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

func entriesOf(es []node.Entry) []Entry {
	out := make([]Entry, 0, len(es))
	for _, e := range es {
		out = append(out, EntryOf(e))
	}
	return out
}

// RoomOf renders a room as room/list shows it.
func RoomOf(r node.RoomInfo) Room {
	out := Room{ID: r.ID, Label: r.Label, Members: []Member{}, Admins: append([]string{}, r.Admins...), Pending: []Change{},
		NoEffect: []NoEffect{}, Forks: []Fork{}, Limits: append([]string{}, r.Limits...), Waiting: len(r.Requests),
		MayBeRemoved: r.MayBeRemoved, Note: r.Note}
	for _, m := range r.Members {
		out.Members = append(out.Members, Member{Node: m.Node, Name: m.Name, Admin: m.Admin})
	}
	for _, c := range r.Pending {
		out.Pending = append(out.Pending, Change{Entry: c.Entry, Kind: c.Kind, Author: c.Author, Target: c.Target, State: c.State, Reason: c.Reason})
	}
	for _, c := range r.NoEffect {
		out.NoEffect = append(out.NoEffect, NoEffect{Entry: c.Entry, Reason: c.Reason})
	}
	for _, f := range r.Forks {
		out.Forks = append(out.Forks, Fork{Author: f.Author, Seq: f.Seq, Entries: f.Entries, Open: f.Open})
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

// RequestOf renders a request for a person.
func RequestOf(q node.RequestView) Request {
	out := Request{ID: q.ID, Kind: q.Kind, Action: q.Action, Room: q.Room, RoomLabel: q.RoomLabel, Node: q.Machine,
		Fingerprint: q.Fingerprint, Name: q.Name, NameFrom: q.NameFrom, RecordedName: q.RecordedName, Role: q.Role, History: q.History, Seconding: q.Seconding,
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
			out.Files = append(out.Files, RequestFile{Path: f.Path, Name: f.Name, Size: f.Size, SHA384: f.SHA384, Type: f.Type, Kept: f.Kept})
		}
	}
	return out
}

// NetworkOf renders a networking state.
func NetworkOf(n node.Network) Network {
	return Network{State: n.State, Listen: n.Listen, Request: n.Request,
		IPv4Only: n.IPv4Only, Proxy: n.Proxy, NoProxy: n.NoProxy, Link: n.Link, LinkOnly: n.LinkOnly}
}

// TransportOf renders a peer's transport; nil for nil.
func TransportOf(t *node.PeerTransport) *Transport {
	if t == nil {
		return nil
	}
	return &Transport{Transport: t.Transport, FallbackSince: Time(t.FallbackSince), Verified: Time(t.Verified),
		VerifiedVia: t.VerifiedVia, Failure: t.Failure, FailedAt: Time(t.FailedAt), UnreachableSince: Time(t.UnreachableSince)}
}

// AlertOf renders an alert.
func AlertOf(a node.Alert) Alert {
	return Alert{Kind: a.Kind, ID: a.ID, Room: a.Room, Text: a.Text, Since: Time(a.Since), Node: a.Node}
}

// TraceOf renders a trace.
func TraceOf(t node.TraceView) TraceResp {
	out := TraceResp{ID: t.ID, Room: t.Room, Saved: t.Saved, Reason: t.Reason, Copies: []Copy{}, Handled: []Handled{},
		From: t.From, FromNode: t.FromNode, FromThisMachine: t.Here, IDShared: t.IDShared}
	for _, c := range t.Copies {
		out.Copies = append(out.Copies, Copy{Node: c.Node, At: Time(c.At), Member: c.Member, Evidence: "position", IDShared: c.IDShared})
	}
	for _, h := range t.Handled {
		out.Handled = append(out.Handled, Handled{Agent: h.Agent, Node: h.Node, FromThisMachine: h.Here, IDShared: h.IDShared, At: Time(h.At)})
	}
	for _, r := range t.To {
		rc := Recipient{Agent: r.Agent, Node: r.Node, FromThisMachine: r.Here, IDShared: r.IDShared}
		if r.Here {
			known, read := r.Known, r.Read
			rc.Known, rc.Read = &known, &read
		}
		out.To = append(out.To, rc)
	}
	for _, f := range t.Files {
		tf := TraceFile{SHA384: f.SHA384, Name: f.Name, Size: f.Size, State: f.State, Holders: []Holder{}}
		for _, h := range f.Holders {
			tf.Holders = append(tf.Holders, Holder{Node: h.Node, At: h.At, Answer: h.Answer})
		}
		out.Files = append(out.Files, tf)
	}
	return out
}

// PreviewOf renders a join preview.
func PreviewOf(p node.Preview) PreviewResp {
	return PreviewResp{State: p.State, Room: JoinRoom{ID: p.Room, Label: p.Label, Create: p.Create}, Role: p.Role,
		History: p.History, Member: p.Member, Admin: p.Admin, AdminName: p.AdminName, Expires: Time(p.Expires), Preview: p.ID}
}

// StatusOf renders the machine at a glance.
func StatusOf(st node.StatusView, listen []string, info Info) Status {
	out := Status{Node: st.Node, Name: st.Name, Human: st.Human, Local: st.Local, IDShared: st.Shared[st.Node], Rooms: roomsOf(st.Rooms),
		Agents: st.Agents, Peers: []Peer{}, Listen: listen, Version: info.Version, PID: info.PID, Features: []string{FeatureSendClientRef, FeatureRelayLabel},
		Network: statusNetwork(st), Waiting: st.Waiting, Levels: st.Levels, Reach: st.Reach}
	if out.Levels == nil {
		out.Levels = []store.AgentLevel{}
	}
	for _, a := range st.Allowances {
		out.Permissions = append(out.Permissions, PermissionOf(a))
	}
	out.Files = FilesUsage{Held: st.Files.Held, Budget: st.Files.Budget, Unknown: st.Files.Unknown, UnknownBytes: st.Files.UnknownBytes}
	out.UIFault = info.UIFault
	for _, q := range st.Quarantined {
		out.Quarantined = append(out.Quarantined, Quarantined{ID: q.Room, Label: q.Label, Reason: q.Reason})
	}
	for i := range out.Rooms {
		for k := range out.Rooms[i].Members {
			out.Rooms[i].Members[k].IDShared = st.Shared[out.Rooms[i].Members[k].Node]
		}
		for _, w := range st.Writers[out.Rooms[i].ID] {
			out.Rooms[i].Agents = append(out.Rooms[i].Agents, Writer{Agent: w.Agent, LastSeen: Time(w.Last)})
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
		out.Peers = append(out.Peers, Peer{Node: p.Node, Name: p.Name, IDShared: st.Shared[p.Node], Rooms: p.Rooms, Addrs: p.Addrs, Held: p.Held, LastHeard: Time(p.LastHeard),
			Links: p.Links, Offered: p.Offered, Transport: TransportOf(p.Transport)})
	}
	return out
}

// statusNetwork is the latest decision, with what is applied when it
// differs.
func statusNetwork(st node.StatusView) Network {
	n := NetworkOf(st.Network)
	n.ProxyAuth = st.ProxyAuth && n.Proxy != ""
	switch {
	case st.Decided.State != "" && st.Decided.Request != st.Network.Request:
		n = NetworkOf(st.Decided)
		n.Applied, n.Reason = st.Network.State, "being applied"
	case st.Fault != "" && st.Network.State == node.NetworkOn:
		n.Applied, n.Reason = node.NetworkOutbound, st.Fault
	case st.Fault != "" && st.Network.State == node.NetworkOff && st.Decided.State != node.NetworkOff:
		// The decision's proxy could not be built: nothing is dialled.
		n = NetworkOf(st.Decided)
		n.Applied, n.Reason = node.NetworkOff, st.Fault
	}
	return n
}
