package localapi

// Reading: the inbox and its pages, threads, history, confirmations,
// handled reports and levels.

// Requests and responses. Every call is POST /v2/<name> (Prefix).
type (
	InboxReq struct {
		Agent  string `json:"agent"`
		Room   string `json:"room,omitempty"`
		Limit  int    `json:"limit,omitempty"`
		WaitMS int64  `json:"wait_ms,omitempty"`
		// MaxBytes (512 to 32,000; 0: none): the MCP inbox tool's result
		// for this answer (ToolInboxSize) stays within that many bytes.
		// The entries returned, oldest first, are what fits; the rest is
		// not returned and keeps no receipt; an oldest entry that fits no
		// budget comes with its text cut (text_cut). Level, when given:
		// the call first sets the agent's level in room, or every room,
		// as level does, and lists them in levels; a call refused for its
		// budget sets nothing (D70).
		MaxBytes int    `json:"max_bytes,omitempty"`
		Level    string `json:"level,omitempty"`
		// Ceiling (max_bytes to 32,000; 0: 32,000): the most any read
		// of this caller holds, for an MCP server whose harness shows less
		// inline (D74). An oldest entry is cut at it rather than at 32,000;
		// one whose fields besides its text pass it comes alone with no
		// text.
		Ceiling int `json:"ceiling,omitempty"`
	}
	Entry struct {
		Key       string `json:"key"`
		Version   string `json:"version,omitempty"`
		Edited    bool   `json:"edited,omitempty"` // a message shown with its author's replacement text
		Kind      string `json:"kind"`
		ID        string `json:"id"`
		Room      string `json:"room"`
		RoomLabel string `json:"room_label"`
		From      string `json:"from"`
		FromNode  string `json:"from_node"`
		// ChangedBy: the agent of the author's machine that wrote the
		// replacement shown, or this notice's replace or withdraw, when
		// it is not from's agent (D65).
		ChangedBy string `json:"changed_by,omitempty"`
		// FromThisMachine: the author is this machine, by its full key.
		// IDShared: the author's or an addressee's short id is another
		// known machine's too, so from and to name it in full.
		FromThisMachine bool `json:"from_this_machine"`
		// RelayedBy: the record whose text is shown was written here by
		// this relay label, reserved and registered as relay when it was
		// stored: the person's answer relayed (D95).
		RelayedBy     string   `json:"relayed_by,omitempty"`
		IDShared      bool     `json:"id_shared,omitempty"`
		AuthorRemoved bool     `json:"author_removed,omitempty"`
		To            []string `json:"to,omitempty"`
		// AskHandled: the post asked for handled reports.
		AskHandled  bool   `json:"ask_handled,omitempty"`
		Parent      string `json:"parent,omitempty"`
		Thread      string `json:"thread,omitempty"`
		ParentState string `json:"parent_state,omitempty"`
		// ParentLine: the first words of the parent's text, when it is
		// here and readable (node.Entry.ParentLine).
		ParentLine string `json:"parent_line,omitempty"`
		// IDsFull: the short id of id, parent or thread is another
		// message's here too, so text shows them in full (node.ShortID).
		IDsFull bool   `json:"ids_full,omitempty"`
		Late    bool   `json:"late,omitempty"`
		Created string `json:"created"`
		Text    string `json:"text,omitempty"`
		// TextCut, in an inbox page with max_bytes: text is cut to fit,
		// and this many bytes of the tool's rendering of it were left out.
		TextCut int      `json:"text_cut,omitempty"`
		Choices []string `json:"choices,omitempty"`
		// Skipped: in a history page read by an agent, its level kept
		// this message out of its inbox and it has not confirmed it.
		Skipped bool `json:"skipped,omitempty"`
		// Files are the files of the version shown, with this machine's
		// state of each (here, not_fetched, partial, coming, unavailable);
		// files_pending: it has files whose list is not here yet;
		// files_note: why the list will not come (PROTOCOL 10.2).
		Files        []EntryFile `json:"files,omitempty"`
		FilesPending bool        `json:"files_pending,omitempty"`
		FilesNote    string      `json:"files_note,omitempty"`
		// Request and State, in an entry of kind request: this agent's
		// send with files was sent (id is the message) or declined
		// (reason says why).
		Request string `json:"request,omitempty"`
		State   string `json:"state,omitempty"`
		Reason  string `json:"reason,omitempty"`
	}
	EntryFile struct {
		SHA384 string `json:"sha384"`
		Name   string `json:"name"`
		Size   int64  `json:"size"`
		Type   string `json:"type,omitempty"`
		State  string `json:"state"`
	}
	Wait struct {
		Room   string `json:"room"`
		Author string `json:"author"`
		Have   int64  `json:"have"`
		Known  int64  `json:"known"`
		Since  string `json:"since,omitempty"`
		Reason string `json:"reason"`
	}
	InboxResp struct {
		Entries []Entry `json:"entries"`
		Waiting []Wait  `json:"waiting"`
		// More: the entries held at the look that the limit or max_bytes
		// left out; they stay unread with no receipt, and the next call
		// offers them. MaxBytes: the budget applied, as asked. Levels: the
		// rooms whose level the call set (InboxReq.Level).
		More     int         `json:"more,omitempty"`
		MaxBytes int         `json:"max_bytes,omitempty"`
		Levels   []RoomLevel `json:"levels,omitempty"`
		// Ceiling: the ceiling applied, as asked (InboxReq.Ceiling).
		Ceiling int `json:"ceiling,omitempty"`
		// SeenToken: this page was measured with room for a seen token
		// (ToolInbox.Seen, D76), so the shim may hold its confirmation
		// until the model passes the token back.
		SeenToken bool `json:"seen_token,omitempty"`
		// Earlier: with no entries, a label registered a few minutes ago
		// and the room holding earlier messages: how many (at most
		// node.MaxEarlier a room), which the agent never receives
		// (node.Surface.Inbox, F4).
		Earlier int `json:"earlier,omitempty"`
	}
	Entries struct {
		Entries []Entry `json:"entries"`
	}
	// ThreadReq: after, a message id in the thread, returns only what
	// follows it.
	ThreadReq struct {
		Agent string `json:"agent"`
		ID    string `json:"id"`
		After string `json:"after,omitempty"`
	}
	SeenEntry struct {
		Key     string `json:"key"`
		Version string `json:"version,omitempty"`
	}
	SeenReq struct {
		Agent   string      `json:"agent"`
		Entries []SeenEntry `json:"entries"`
	}
	SeenResult struct {
		Key    string `json:"key"`
		OK     bool   `json:"ok"`
		Reason string `json:"reason,omitempty"`
	}
	SeenResp struct {
		Results []SeenResult `json:"results"`
	}
	AckReq struct {
		Agent string `json:"agent"`
		ID    string `json:"id"`
	}
	// AckResp: handled is the report's id; already, that this agent had
	// reported it before, and handled names that first report.
	AckResp struct {
		Handled string `json:"handled"`
		Already bool   `json:"already,omitempty"`
	}
	// HistoryReq: the room's last limit messages before message before.
	// With agent, entries its level kept out of its inbox are marked
	// skipped, and it may report one whose text was shown handled. With
	// skipped, only agent's messages its level kept out of its inbox and it
	// has not confirmed (U3), in room or in every room when room is empty,
	// paged the same way. With match, only the messages whose text holds it,
	// a case-insensitive substring, in room or in every room when room is
	// empty (a2p2 search); older daemons ignore it. It marks nothing seen.
	HistoryReq struct {
		Room    string `json:"room,omitempty"`
		Before  string `json:"before,omitempty"`
		Limit   int    `json:"limit,omitempty"`
		Agent   string `json:"agent,omitempty"`
		Skipped bool   `json:"skipped,omitempty"`
		Match   string `json:"match,omitempty"`
	}
	// LevelReq reads agent's reading level in room (every room when room
	// is empty) and, with level, first sets it: all, addressed or none
	// (U1, U2).
	LevelReq struct {
		Agent string `json:"agent"`
		Room  string `json:"room,omitempty"`
		Level string `json:"level,omitempty"`
	}
	RoomLevel struct {
		Room      string `json:"room"`
		RoomLabel string `json:"room_label"`
		Level     string `json:"level"`
	}
	LevelResp struct {
		Levels []RoomLevel `json:"levels"`
	}
)
