package localapi

import (
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/wire"
)

type (
	LeaveReq struct {
		Room    string `json:"room"`
		Pending bool   `json:"pending,omitempty"`
	}

	RoomReq struct {
		Room string `json:"room"`
	}

	InviteReq struct {
		Room    string `json:"room"`
		History bool   `json:"history,omitempty"`
		Role    string `json:"role,omitempty"`

		Make bool `json:"make,omitempty"`
	}

	InviteResp struct {
		Token   string `json:"token"`
		Expires string `json:"expires"`
		Room    string `json:"room"`
		Made    bool   `json:"made,omitempty"`
	}

	// InviteFate is what became of an invite. State is empty while it waits for its
	// computer, then that of the request, or "expired" or "revoked".
	InviteFate struct {
		Request string `json:"request,omitempty"`
		State   string `json:"state"`
		Reason  string `json:"reason,omitempty"`
	}

	JoinReq struct {
		Token string `json:"token"`
	}

	JoinRoom struct {
		ID    string `json:"id"`
		Label string `json:"label"`
	}

	PreviewResp struct {
		Room    JoinRoom `json:"room"`
		Role    string   `json:"role"`
		History bool     `json:"history"`
		Member  bool     `json:"member"`
		Admin   string   `json:"admin"`
		Expires string   `json:"expires"`
		Preview string   `json:"preview"`
		// Joined: the invite was used here and this machine is a member; there is nothing to accept.
		Joined bool `json:"joined,omitempty"`
	}

	AcceptReq struct {
		Token   string `json:"token"`
		Preview string `json:"preview"`
		WaitMS  int64  `json:"wait_ms,omitempty"`
	}

	AcceptResp struct {
		State  string `json:"state"`
		Room   string `json:"room,omitempty"`
		Reason string `json:"reason,omitempty"`
		Role   string `json:"role,omitempty"`
		Note   string `json:"note,omitempty"`
		// RetryMS: with state "limited", accept again after this.
		RetryMS int64 `json:"retry_ms,omitempty"`
	}

	MemberReq struct {
		Room string `json:"room"`
		Node string `json:"node"`
	}

	ChangeResp struct {
		Request string  `json:"request"`
		Terms   Request `json:"terms"`
	}

	RoomListReq struct {
		Room string `json:"room,omitempty"`
	}

	Member struct {
		Node     string `json:"node"`
		Name     string `json:"name,omitempty"`
		Admin    bool   `json:"admin,omitempty"`
		IDShared bool   `json:"id_shared,omitempty"`
	}

	Change struct {
		Kind   string `json:"kind"`
		Author string `json:"author"`
		Target string `json:"target,omitempty"`
		State  string `json:"state,omitempty"`
		Reason string `json:"reason,omitempty"`
	}

	NoEffect struct {
		Entry  string `json:"entry"`
		Reason string `json:"reason"`
	}

	Fork struct {
		Author string `json:"author"`
		Seq    int64  `json:"seq"`
		Open   bool   `json:"open,omitempty"`
	}

	RecordConflict struct {
		Author     string `json:"author"`
		Epoch      string `json:"epoch"`
		Seq        int64  `json:"seq"`
		Refused    string `json:"refused"`
		Held       string `json:"held,omitempty"`
		ObservedMS int64  `json:"observed_ms"`
	}

	Room struct {
		ID       string     `json:"id"`
		Label    string     `json:"label"`
		Members  []Member   `json:"members"`
		Admins   []string   `json:"admins"`
		Pending  []Change   `json:"pending"`
		NoEffect []NoEffect `json:"no_effect"`
		Forks    []Fork     `json:"forks"`
		Limits   []string   `json:"limits"`

		Conflicts     []RecordConflict `json:"record_conflicts,omitempty"`
		MoreConflicts bool             `json:"more_record_conflicts,omitempty"`

		Waiting int `json:"waiting"`

		MayBeRemoved bool `json:"may_be_removed,omitempty"`

		// AloneSince is the last contact with another computer about the room, if that is long ago.
		AloneSince string `json:"alone_since,omitempty"`

		// Quiet marks a room a short status leaves out.
		Quiet bool `json:"quiet,omitempty"`

		Note string `json:"note,omitempty"`

		Agents []Writer `json:"agents,omitempty"`

		Files *RoomFiles `json:"files,omitempty"`

		RecordForks int `json:"record_forks,omitempty"`
	}

	Writer struct {
		Agent    string `json:"agent"`
		LastSeen string `json:"last_seen"`

		Listening bool `json:"listening,omitempty"`
		// Inactive is that of node.WriterView.
		Inactive bool `json:"inactive,omitempty"`
	}

	RoomsResp struct {
		Rooms []Room `json:"rooms"`
	}
)

func RoomOf(r node.RoomInfo) Room {
	out := Room{ID: r.ID, Label: r.Label, Members: []Member{}, Admins: append([]string{}, r.Admins...), Pending: []Change{},
		NoEffect: []NoEffect{}, Forks: []Fork{}, Limits: append([]string{}, r.Limits...), Waiting: len(r.Requests),
		MayBeRemoved: r.MayBeRemoved, AloneSince: Time(r.AloneSince), Note: r.Note, Quiet: r.Quiet}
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

func PreviewOf(p node.Preview) PreviewResp {
	return PreviewResp{Room: JoinRoom{ID: p.Room, Label: p.Label}, Role: p.Role,
		History: p.History, Member: p.Member, Admin: p.Admin, Expires: Time(p.Expires), Preview: p.ID, Joined: p.State == wire.JoinStateSigned}
}

func acceptOf(o node.JoinOutcome) AcceptResp {
	return AcceptResp{State: o.State, Room: o.Room, Reason: o.Reason, Role: o.Role, Note: o.Note, RetryMS: o.Retry.Milliseconds()}
}

func writerOf(w node.WriterView) Writer {
	return Writer{Agent: w.Agent, LastSeen: Time(w.Last), Listening: w.Listening, Inactive: w.Inactive}
}
