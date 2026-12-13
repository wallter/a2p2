package localapi

// The requests a person decides and the confirm that decides them; Empty
// is the answer of a call with nothing to say.

// Requests and responses. Every call is POST /v2/<name> (Prefix).
type (
	// Request is a decision waiting for (or taken by) this machine's
	// person, every term its own field. Node is the full node id and
	// Fingerprint the same grouped for reading.
	Request struct {
		ID          string `json:"id"`
		Kind        string `json:"kind"`
		Action      string `json:"action"`
		Room        string `json:"room"`
		RoomLabel   string `json:"room_label"`
		Node        string `json:"node"`
		Fingerprint string `json:"fingerprint"`
		Name        string `json:"name,omitempty"`
		// NameFrom says who chose name: machine (the machine asking to
		// join), admin (the admin whose entry this seconds) or here.
		// RecordedName is the name the room records for the machine.
		NameFrom     string `json:"name_from,omitempty"`
		RecordedName string `json:"recorded_name,omitempty"`
		Role         string `json:"role,omitempty"`
		History      bool   `json:"history"`
		Seconding    bool   `json:"seconding,omitempty"`
		Created      string `json:"created"`
		Deadline     string `json:"deadline,omitempty"`
		// Text says exactly what approving it does.
		Text string `json:"text"`
		// Warning, when set, is said beside text before deciding; it is
		// not part of what is approved.
		Warning string `json:"warning,omitempty"`
		// For kind send_files (PROTOCOL 10.6): the agent that asked, the
		// effective recipients (to, or ["everyone"] with members, the
		// room's member count; for a replacement, its message's), the
		// parent and, for a reply to its author, that author, the message
		// and version replaced, the first line and the whole text (body,
		// each line escaped), the files with each path as resolved from
		// the file opened and escaped (10.8), and terms, the SHA-384 the
		// approval covers, which confirm must send back.
		Agent       string        `json:"agent,omitempty"`
		To          []string      `json:"to,omitempty"`
		Members     int           `json:"members,omitempty"`
		ReplyTo     string        `json:"reply_to,omitempty"`
		ReplyAuthor string        `json:"reply_author,omitempty"`
		Replaces    *Replaced     `json:"replaces,omitempty"`
		TextLine    string        `json:"text_line,omitempty"`
		Body        string        `json:"body,omitempty"`
		Files       []RequestFile `json:"files,omitempty"`
		Terms       string        `json:"terms,omitempty"`
	}
	Replaced struct {
		ID      string `json:"id"`
		Version string `json:"version,omitempty"`
		Line    string `json:"line"`
	}
	RequestFile struct {
		Path   string `json:"path"`
		Name   string `json:"name"`
		Size   int64  `json:"size"`
		SHA384 string `json:"sha384"`
		Type   string `json:"type,omitempty"`
		// Kept: kept from the version replaced (path is sha384:<hex>).
		Kept bool `json:"kept,omitempty"`
	}
	RequestsResp struct {
		Requests []Request `json:"requests"`
	}
	ConfirmReq struct {
		ID      string `json:"id"`
		Approve bool   `json:"approve"`
		// NotCaughtUpOK is the person's second approval after a first
		// answered reason not_caught_up; it is recorded with the request.
		NotCaughtUpOK bool `json:"not_caught_up_ok,omitempty"`
		// Terms is the terms digest the person was shown; an approval of
		// a send_files request needs it equal to the request's terms.
		Terms string `json:"terms,omitempty"`
		// Text is the request's text as the person was shown it
		// (Request.Text); required. A decision is refused, with nothing
		// decided, unless the request is waiting and its text is still
		// the same (D58, node.Surface.Confirm).
		Text string `json:"text,omitempty"`
	}
	ConfirmResp struct {
		ID      string   `json:"id"`
		State   string   `json:"state"`
		Reason  string   `json:"reason,omitempty"`
		Entries []string `json:"entries,omitempty"`
		Effect  string   `json:"effect,omitempty"`
	}
	Empty struct{}
)
