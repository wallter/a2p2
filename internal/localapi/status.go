package localapi

import (
	"os"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

type (
	NetReq struct {
		State  string `json:"state"`
		Listen string `json:"listen,omitempty"`
	}

	Network struct {
		State   string `json:"state"`
		Listen  string `json:"listen,omitempty"`
		Request string `json:"request,omitempty"`

		IPv4Only bool   `json:"ipv4_only,omitempty"`
		Applied  string `json:"applied,omitempty"`
		Reason   string `json:"reason,omitempty"`
	}

	NetResp struct {
		Network
	}

	StatusReq struct {
		OpenFiles bool `json:"open_files,omitempty"`
		PeersOnly bool `json:"peers_only,omitempty"`

		LocalAgent string `json:"local_agent,omitempty"`

		Brief bool `json:"brief,omitempty"`

		Agent string `json:"agent,omitempty"`
	}

	Peer struct {
		Node     string   `json:"node"`
		Name     string   `json:"name,omitempty"`
		IDShared bool     `json:"id_shared,omitempty"`
		Addrs    []string `json:"addrs,omitempty"`

		Held []addrbook.HeldAddr `json:"held,omitempty"`

		Mismatches []addrbook.Mismatch `json:"mismatches,omitempty"`
		LastHeard  string              `json:"last_heard,omitempty"`

		Joined string `json:"joined,omitempty"`

		WaitsConfirm bool `json:"waits_confirm,omitempty"`

		OtherVersion bool `json:"other_version,omitempty"`

		// NoAnswer: it answers at none of its addresses; the text says what to do.
		NoAnswer *node.NoAnswer `json:"no_answer,omitempty"`
	}

	BriefStatus struct {
		Node  string `json:"node"`
		Local string `json:"local"`
	}

	Joining struct {
		Room      string `json:"room"`
		RoomLabel string `json:"room_label"`
		Since     string `json:"since"`
		// NotSent is why the admin does not know of the join yet, and what to do.
		NotSent string `json:"not_sent,omitempty"`
		// Failed is why the join ended without this machine becoming a member.
		Failed string `json:"failed,omitempty"`
	}

	OpenFiles struct {
		Used      uint64 `json:"used,omitempty"`
		Limit     uint64 `json:"limit"`
		Exhausted string `json:"exhausted,omitempty"`
	}

	Status struct {
		OpenFiles *OpenFiles `json:"open_files,omitempty"`
		Node      string     `json:"node"`
		Name      string     `json:"name"`
		Human     string     `json:"human"`
		Local     string     `json:"local"`

		IDShared      bool          `json:"id_shared,omitempty"`
		Rooms         []Room        `json:"rooms"`
		Agents        []store.Agent `json:"agents"`
		AgentsOmitted int           `json:"agents_omitted,omitempty"`

		// Listeners is by agent ID. An agent that is not in it had none since
		// ListenersSince, when the daemon started.
		Listeners      map[string]node.Listener `json:"listeners,omitempty"`
		ListenersSince string                   `json:"listeners_since,omitempty"`

		Peers   []Peer  `json:"peers"`
		Network Network `json:"network"`
		Waiting int     `json:"waiting"`
		// Questions is how many questions wait for the person's answer.
		Questions int `json:"questions,omitempty"`
		// Joining is the joins of this machine that wait for their admin, and those that failed.
		Joining []Joining `json:"joining,omitempty"`
		Listen  []string  `json:"listen"`
		Version string    `json:"version"`
		PID     int       `json:"pid"`

		Levels []store.AgentLevel `json:"levels"`

		Reach node.Reach `json:"reach"`

		Files FilesUsage `json:"files"`

		// Storage is what is wrong with the disk that holds the home.
		Storage *Storage `json:"storage,omitempty"`

		// Clock is what is wrong with the clocks, a sentence each.
		Clock []string `json:"clock,omitempty"`

		// Database is the size in bytes of the database with its write-ahead log.
		Database int64 `json:"database,omitempty"`

		Quarantined []Quarantined `json:"quarantined,omitempty"`

		Permissions []Permission `json:"permissions,omitempty"`

		Unattended *Unattended `json:"unattended,omitempty"`

		UIFault string `json:"ui_fault,omitempty"`

		// Door is the door for a phone, nil while it is off.
		Door *StatusDoor `json:"door,omitempty"`
	}

	Storage struct {
		Kind  string `json:"kind"`
		Text  string `json:"text"`
		Fix   string `json:"fix"`
		Since string `json:"since"`
	}

	Unattended struct {
		Count   int    `json:"count"`
		Last    string `json:"last"`
		Command string `json:"command"`
	}

	Quarantined struct {
		ID     string `json:"id"`
		Label  string `json:"label"`
		Reason string `json:"reason"`
	}

	UIResp struct {
		URL string `json:"url"`
	}
)

func NetworkOf(n node.Network) Network {
	return Network{State: n.State, Listen: n.Listen, Request: n.Request, IPv4Only: n.IPv4Only}
}

func StatusOf(st node.StatusView, listen []string, info Info) Status {
	out := Status{Node: st.Node, Name: st.Name, Human: st.Human, Local: st.Local, IDShared: st.Shared[st.Node], Rooms: roomsOf(st.Rooms),
		Agents: st.Agents, Peers: []Peer{}, Listen: listen, Version: info.Version, PID: info.PID,
		Network: statusNetwork(st), Waiting: st.Waiting, Questions: st.Questions, Levels: st.Levels, Reach: st.Reach, Clock: st.Clock}
	if out.Levels == nil {
		out.Levels = []store.AgentLevel{}
	}
	if f := st.Storage; f != nil {
		out.Storage = &Storage{Kind: f.Kind, Text: f.What(), Fix: f.Do(), Since: Time(f.Since)}
	}
	if len(st.Grants)+len(st.Allowances) > 0 {
		out.Permissions = append(grantsOf(st.Grants), permissionsOf(st.Allowances)...)
	}
	out.Files = FilesUsage{Held: st.Files.Held, Budget: st.Files.Budget, Unknown: st.Files.Unknown, UnknownBytes: st.Files.UnknownBytes}
	out.UIFault = info.UIFault
	for _, j := range st.Joining {
		o := Joining{Room: j.Room, RoomLabel: j.Label, Since: Time(j.Created)}
		if j.State == store.JoinAccepted {
			o.NotSent = j.Reason
		} else {
			o.Failed = node.JoinRefusedText(j.Reason)
		}
		out.Joining = append(out.Joining, o)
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
			WaitsConfirm: p.WaitsConfirm, OtherVersion: p.OtherVersion, NoAnswer: p.NoAnswer})
	}
	return out
}

// BeingApplied is the reason of a network state that is still changing. Any
// other reason is why this machine cannot listen.
const BeingApplied = "being applied"

func statusNetwork(st node.StatusView) Network {
	n := NetworkOf(st.Network)
	switch {
	case st.Decided.State != "" && st.Decided.Request != st.Network.Request:
		n = NetworkOf(st.Decided)
		n.Applied, n.Reason = st.Network.State, BeingApplied
	case st.Fault != "" && st.Network.State == node.NetworkOn:
		n.Applied, n.Reason = node.NetworkOutbound, st.Fault
	}
	return n
}

func databaseSize(path string) int64 {
	var n int64
	for _, p := range []string{path, path + "-wal"} {
		if st, err := os.Stat(p); err == nil {
			n += st.Size()
		}
	}
	return n
}
