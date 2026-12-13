package localapi

// Tracing one message, and the alerts of the machine.

// Requests and responses. Every call is POST /v2/<name> (Prefix).
type (
	IDReq struct {
		ID string `json:"id"`
	}
	// Copy: machine node showed this one, at the time at (this machine's
	// observation), that it holds the author's stream up to the message's
	// position. Evidence is "position": it does not tell forks apart.
	// Member is membership now.
	Copy struct {
		Node     string `json:"node"`
		At       string `json:"at"`
		Member   bool   `json:"member"`
		Evidence string `json:"evidence"`
		IDShared bool   `json:"id_shared,omitempty"`
	}
	// Handled: at is when the report was written, as its author signed it.
	// agent is written as entries write from; node is the writer's key.
	Handled struct {
		Agent           string `json:"agent"`
		Node            string `json:"node"`
		FromThisMachine bool   `json:"from_this_machine"`
		IDShared        bool   `json:"id_shared,omitempty"`
		At              string `json:"at"`
	}
	// TraceResp: saved is true when this machine holds the message's
	// signed header; reason is the state of its text here. An id not held
	// here is an error.
	TraceResp struct {
		ID     string `json:"id"`
		Room   string `json:"room"`
		Saved  bool   `json:"saved"`
		Reason string `json:"reason"`
		// From, from_node, from_this_machine and id_shared: the message's
		// author, as an entry gives them (D65).
		From            string    `json:"from"`
		FromNode        string    `json:"from_node"`
		FromThisMachine bool      `json:"from_this_machine"`
		IDShared        bool      `json:"id_shared,omitempty"`
		Copies          []Copy    `json:"copies"`
		Handled         []Handled `json:"handled"`
		// Files are the files of the winning version, with what this
		// machine holds of each and each member's last answer.
		Files []TraceFile `json:"files,omitempty"`
		// To: the message's addressees, as signed (F3).
		To []Recipient `json:"to,omitempty"`
	}
	// Recipient is one addressee of a traced message. Known and Read are
	// there only for an agent of this machine: whether its label is
	// registered here and whether this daemon has its Seen or handled
	// report. Another machine's agent has neither: no read state crosses
	// machines.
	Recipient struct {
		Agent           string `json:"agent"`
		Node            string `json:"node"`
		FromThisMachine bool   `json:"this_machine"`
		IDShared        bool   `json:"id_shared,omitempty"`
		Known           *bool  `json:"known_here,omitempty"`
		Read            *bool  `json:"read,omitempty"`
	}
	TraceFile struct {
		SHA384  string   `json:"sha384"`
		Name    string   `json:"name"`
		Size    int64    `json:"size"`
		State   string   `json:"state"`
		Holders []Holder `json:"holders"`
	}
	WaitReq struct {
		WaitMS int64 `json:"wait_ms,omitempty"`
	}
	Alert struct {
		Kind  string `json:"kind"`
		ID    string `json:"id"`
		Room  string `json:"room"`
		Text  string `json:"text"`
		Since string `json:"since,omitempty"`
		// Node is the peer a network alert is about.
		Node string `json:"node,omitempty"`
	}
	AlertsResp struct {
		Alerts []Alert `json:"alerts"`
	}
)
