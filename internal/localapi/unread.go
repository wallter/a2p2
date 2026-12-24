package localapi

type (
	UnreadReq struct {
		Harness string `json:"harness"`
		Cwd     string `json:"cwd"`
		Lines   bool   `json:"lines,omitempty"`
		Agent   string `json:"agent,omitempty"`

		Label string `json:"label,omitempty"`

		Session Session `json:"session,omitzero"`
		// Tell asks for Told: the caller prints what is new.
		Tell bool `json:"tell,omitempty"`

		Room string `json:"room,omitempty"`
	}

	RoomCount struct {
		Room  string `json:"room"`
		Label string `json:"label"`
		Count int    `json:"count"`
		ToYou int    `json:"to_you,omitempty"`
	}

	FirstLine struct {
		ID   string `json:"id"`
		Room string `json:"room"`
		From string `json:"from"`

		ChangedBy       string `json:"changed_by,omitempty"`
		Edited          bool   `json:"edited,omitempty"`
		FromThisMachine bool   `json:"from_this_machine"`
		IDShared        bool   `json:"id_shared,omitempty"`
		IDsFull         bool   `json:"ids_full,omitempty"`
		Line            string `json:"line"`
	}

	Unread struct {
		Agent string `json:"agent,omitempty"`
		Count int    `json:"count"`

		// Chosen: the session was told its name, which is not that of its folder.
		Chosen bool `json:"chosen,omitempty"`
		// Told: an earlier request with Tell got all of this.
		Told bool `json:"told,omitempty"`

		// UsesA2P2: the agent made a request in its own name lately
		// (node.Surface.UsesA2P2). A daemon that grants no wake wait leaves
		// it out.
		UsesA2P2 bool `json:"uses_a2p2,omitempty"`

		Rooms []RoomCount `json:"rooms,omitempty"`
		First []FirstLine `json:"first,omitempty"`

		// Several, without Agent and Count: a hook gave no name and these of the
		// agents that use its folder have unread mail (D203).
		Several []AgentCount `json:"several,omitempty"`
	}

	AgentCount struct {
		Agent string `json:"agent"`
		Count int    `json:"count"`
	}
)
