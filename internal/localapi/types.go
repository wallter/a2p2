package localapi

import (
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

type (
	RegisterReq struct {
		Harness string `json:"harness"`
		Label   string `json:"label,omitempty"`
		Cwd     string `json:"cwd,omitempty"`
		// Shell asks for the agent of the folder Cwd (D200).
		Shell bool `json:"shell,omitempty"`

		Unattended string `json:"unattended,omitempty"`
	}
	RegisterResp struct {
		store.Agent
		Features []string `json:"features,omitzero"`
		NewHere  bool     `json:"new_here,omitempty"` // no agent was in the shell's folder
	}
	SendReq struct {
		Agent string `json:"agent"`
		Room  string `json:"room,omitempty"`
		Text  string `json:"text"`

		To         []string `json:"to,omitzero"`
		ReplyTo    string   `json:"reply_to,omitempty"`
		AskHandled bool     `json:"ask_handled,omitempty"`
		Replaces   string   `json:"replaces,omitempty"`
		Choices    []string `json:"choices,omitempty"`

		AllowSecret bool `json:"allow_secret,omitempty"`

		Thread bool `json:"thread,omitempty"`

		ReplyVersion string `json:"reply_version,omitempty"`

		Files []string `json:"files,omitzero"`

		ClientRef string `json:"client_ref,omitempty"`
	}

	SendFilesResp struct {
		Request       string         `json:"request"`
		State         string         `json:"state"`
		Message       string         `json:"message,omitempty"`
		RoomLabel     string         `json:"room_label,omitempty"`
		To            []string       `json:"to,omitempty"`
		ToOmitted     int            `json:"to_omitted,omitempty"`
		NotRegistered []string       `json:"not_registered,omitempty"`
		NotSeen       []string       `json:"not_seen,omitempty"`
		OnlyMachine   bool           `json:"only_machine,omitempty"`
		Quiet         []QuietMachine `json:"quiet,omitempty"`
		IdleHere      []IdleAgent    `json:"idle_here,omitempty"`
		NewMail
	}

	FetchReq struct {
		Agent   string `json:"agent"`
		Room    string `json:"room,omitempty"`
		SHA384  string `json:"sha384"`
		Message string `json:"message,omitempty"`
		WaitMS  int64  `json:"wait_ms,omitempty"`
	}

	FetchResp struct {
		FromShared *bool    `json:"from_shared,omitempty"`
		State      string   `json:"state"`
		Message    string   `json:"message,omitempty"`
		Name       string   `json:"name,omitempty"`
		Path       string   `json:"path,omitempty"`
		Size       int64    `json:"size"`
		Have       int64    `json:"have,omitempty"`
		From       string   `json:"from,omitempty"`
		Reason     string   `json:"reason,omitempty"`
		Holders    []Holder `json:"holders,omitempty"`
	}

	Holder = node.FetchHolder

	RoomFilesReq struct {
		Room string `json:"room"`
		Mode string `json:"mode,omitempty"`
		Ask  *bool  `json:"ask,omitempty"`
	}

	RoomFiles struct {
		Mode   string `json:"mode"`
		Held   int64  `json:"held"`
		Budget int64  `json:"budget"`

		Ask bool `json:"ask"`
	}

	FilesUsage struct {
		Held    int64 `json:"held"`
		Budget  int64 `json:"budget"`
		Unknown int64 `json:"unknown,omitempty"`

		UnknownBytes int64 `json:"unknown_bytes,omitempty"`
	}

	SendResp struct {
		ID string `json:"id"`

		Message   string   `json:"message"`
		Room      string   `json:"room"`
		RoomLabel string   `json:"room_label"`
		To        []string `json:"to,omitempty"`

		ToOmitted int `json:"to_omitted,omitempty"`

		NotRegistered []string `json:"not_registered,omitempty"`

		NotSeen []string `json:"not_seen,omitempty"`

		OnlyMachine bool `json:"only_machine,omitempty"`

		Already bool `json:"already,omitempty"`
		// ParentEdited is set with Already when the message replied to has been
		// replaced or withdrawn, so that the retry reports nothing handled.
		ParentEdited bool `json:"parent_edited,omitempty"`

		Quiet []QuietMachine `json:"quiet,omitempty"`
		// IdleHere names the addressees on this machine idle for days.
		IdleHere []IdleAgent `json:"idle_here,omitempty"`
		NewMail
	}

	// NewMail is the sender's unread mail that no inbox read has shown it.
	NewMail struct {
		NewUnread  int    `json:"new_unread,omitempty"`
		NewestFrom string `json:"newest_from,omitempty"`
	}

	IdleAgent struct {
		Agent      string `json:"agent"`
		LastActive string `json:"last_active"`
		IdleDays   int    `json:"idle_days"`
	}

	QuietMachine struct {
		Machine   string `json:"machine"`
		LastHeard string `json:"last_heard,omitempty"`
	}
)

type (
	InboxReq struct {
		Agent  string   `json:"agent"`
		Room   string   `json:"room,omitempty"`
		Rooms  []string `json:"rooms,omitzero"`
		Limit  int      `json:"limit,omitempty"`
		WaitMS int64    `json:"wait_ms,omitempty"`

		MaxBytes int    `json:"max_bytes,omitempty"`
		Level    string `json:"level,omitempty"`

		CompactPreviews bool `json:"compact_previews,omitempty"`

		Ceiling int `json:"ceiling,omitempty"`

		AsSent bool `json:"as_sent,omitempty"`

		After string   `json:"after,omitempty"`
		From  []string `json:"from,omitempty"`
		First []string `json:"first,omitempty"`

		NotFirst []string `json:"not_first,omitempty"`
		// NotFrom leaves out messages by author, named as in From.
		NotFrom []string `json:"not_from,omitempty"`
		Thread  string   `json:"thread,omitempty"`

		ThreadAfter string `json:"thread_after,omitempty"`

		OtherAfter string `json:"other_after,omitempty"`

		WaitMark bool `json:"wait_mark,omitempty"`

		Snapshot bool `json:"snapshot,omitempty"`

		SignalOnly bool  `json:"signal_only,omitempty"`
		GroupMS    int64 `json:"group_ms,omitempty"`

		// Wake, with signal_only: a harness hook's wait (node.InboxOpts.Wake).
		Wake bool `json:"wake,omitempty"`

		// Older: the caller shows its reader how many room-wide posts lapsed
		// unread (InboxResp.Older), so the daemon need not say it again.
		Older bool `json:"older,omitempty"`

		// Listen says which listener a waiting call belongs to. Without it the
		// daemon takes each call for a listener of its own.
		Listen *ListenReq `json:"listen,omitempty"`
	}
	ListenReq struct {
		Kind  string    `json:"kind"` // node.ListenWait and the others
		Since time.Time `json:"since"`
		Again bool      `json:"again,omitempty"`
		Until time.Time `json:"until,omitzero"` // when its own time is up
	}
	Entry struct {
		Key       string `json:"key"`
		Version   string `json:"version,omitempty"`
		Edited    bool   `json:"edited,omitempty"`
		Kind      string `json:"kind"`
		ID        string `json:"id"`
		Room      string `json:"room"`
		RoomLabel string `json:"room_label"`
		From      string `json:"from"`
		FromNode  string `json:"from_node"`

		ChangedBy string `json:"changed_by,omitempty"`

		FromThisMachine bool     `json:"from_this_machine"`
		IDShared        bool     `json:"id_shared,omitempty"`
		AuthorRemoved   bool     `json:"author_removed,omitempty"`
		To              []string `json:"to,omitempty"`
		OnlyYou         bool     `json:"only_you,omitempty"` // an unread entry that names the reader alone

		AskHandled  bool   `json:"ask_handled,omitempty"`
		Parent      string `json:"parent,omitempty"`
		Thread      string `json:"thread,omitempty"`
		ParentState string `json:"parent_state,omitempty"`

		ParentLine string `json:"parent_line,omitempty"`

		IDsFull bool   `json:"ids_full,omitempty"`
		Late    bool   `json:"late,omitempty"`
		Created string `json:"created"`
		Text    string `json:"text,omitempty"`

		TextCut int      `json:"text_cut,omitempty"`
		Choices []string `json:"choices,omitempty"`

		Skipped bool `json:"skipped,omitempty"`

		Files        []EntryFile `json:"files,omitempty"`
		FilesPending bool        `json:"files_pending,omitempty"`
		FilesNote    string      `json:"files_note,omitempty"`

		Request string `json:"request,omitempty"`
		State   string `json:"state,omitempty"`
		Reason  string `json:"reason,omitempty"`
	}
	EntryFile struct {
		SHA384 string `json:"sha384"`
		Name   string `json:"name"`
		Size   int64  `json:"size"`
		State  string `json:"state"`
	}

	Wait      struct{}
	InboxResp struct {
		Entries []Entry `json:"entries"`
		Waiting []Wait  `json:"waiting"`

		More       int    `json:"more,omitempty"`
		MoreToYou  int    `json:"more_to_you,omitempty"` // how many of more are for the reader itself
		Older      int    `json:"older,omitempty"`       // room-wide posts that expired unread since the last read (D201)
		ThreadNew  bool   `json:"thread_new,omitempty"`
		ThreadHead string `json:"thread_head,omitempty"`
		OtherNew   bool   `json:"other_new,omitempty"`
		OtherHead  string `json:"other_head,omitempty"`

		ThreadEntries []Entry     `json:"thread_entries,omitempty"`
		SignalOnly    bool        `json:"signal_only,omitempty"`
		Batch         string      `json:"batch,omitempty"`
		Overlap       bool        `json:"overlap,omitempty"`
		Newest        *Entry      `json:"newest,omitempty"`
		Unread        int         `json:"unread,omitempty"`
		ToYou         int         `json:"to_you,omitempty"`
		Mark          string      `json:"mark,omitempty"`
		Oldest        string      `json:"oldest,omitempty"`
		Filtered      []RoomLevel `json:"filtered,omitempty"`

		Earlier int `json:"earlier,omitempty"`

		EarlierRooms []EarlierRoom `json:"earlier_rooms,omitempty"`
	}

	EarlierRoom struct {
		Label  string `json:"label"`
		Select string `json:"select"`
		Count  int    `json:"count"`
	}
	Entries struct {
		Entries []Entry `json:"entries"`
		More    bool    `json:"more,omitempty"`
		// Gap is what a thread view of the first and newest messages left out.
		Gap *ThreadGap `json:"gap,omitempty"`
	}

	MarkResp struct {
		Unread     int    `json:"unread"`
		ToYou      int    `json:"to_you,omitempty"` // how many of unread are for the agent itself
		SignalOnly bool   `json:"signal_only,omitempty"`
		Batch      string `json:"batch,omitempty"`
		Overlap    bool   `json:"overlap,omitempty"`
		Newest     *Entry `json:"newest"`
		Mark       string `json:"mark,omitempty"`
		Oldest     string `json:"oldest,omitempty"`
	}

	MarkCommitReq struct {
		Agent string `json:"agent"`
		Mark  string `json:"mark"`
	}

	MarkCommitResp struct {
		Unconfirmed bool `json:"unconfirmed,omitempty"`
	}

	ThreadReq struct {
		Agent    string `json:"agent"`
		ID       string `json:"id"`
		After    string `json:"after,omitempty"`
		MaxBytes int    `json:"max_bytes,omitempty"`
		// Before, Soft and Ends are those of ViewReq (feature thread_ends).
		Before string `json:"before,omitempty"`
		Soft   bool   `json:"soft,omitempty"`
		Ends   bool   `json:"ends,omitempty"`
	}
	SeenEntry struct {
		Key     string `json:"key"`
		Version string `json:"version,omitempty"`
	}
	SeenReq struct {
		Agent   string      `json:"agent"`
		Entries []SeenEntry `json:"entries"`
		Next    *InboxReq   `json:"next,omitempty"`
	}
	SeenResult struct {
		Key    string `json:"key"`
		OK     bool   `json:"ok"`
		Reason string `json:"reason,omitempty"`
		// Full goes with the reason ambiguous: the ids or versions that start so.
		Full []string `json:"full,omitempty"`
	}
	SeenResp struct {
		Results   []SeenResult `json:"results"`
		Confirmed int          `json:"confirmed,omitempty"`
		Next      *InboxResp   `json:"next,omitempty"`
	}
	AckReq struct {
		Agent string `json:"agent"`
		ID    string `json:"id"`
	}

	AckResp struct {
		Handled string `json:"handled"`
		Already bool   `json:"already,omitempty"`
	}

	HistoryReq struct {
		Room    string `json:"room,omitempty"`
		Before  string `json:"before,omitempty"`
		Limit   int    `json:"limit,omitempty"`
		Agent   string `json:"agent,omitempty"`
		Skipped bool   `json:"skipped,omitempty"`
		Match   string `json:"match,omitempty"`
		// From and MaxBytes mean what they mean for inbox.
		From     []string `json:"from,omitempty"`
		MaxBytes int      `json:"max_bytes,omitempty"`
	}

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
		// NewRooms is the level a room this machine gets later starts at.
		NewRooms string `json:"new_rooms,omitempty"`
	}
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

type (
	Request struct {
		ID          string `json:"id"`
		Kind        string `json:"kind"`
		Action      string `json:"action"`
		Room        string `json:"room"`
		RoomLabel   string `json:"room_label"`
		Node        string `json:"node"`
		Fingerprint string `json:"fingerprint"`
		Name        string `json:"name,omitempty"`

		NameFrom string `json:"name_from,omitempty"`
		Created  string `json:"created,omitempty"`
		Deadline string `json:"deadline,omitempty"`

		Text string `json:"text"`

		Warning string `json:"warning,omitempty"`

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

		Kept bool `json:"kept,omitempty"`
		// Links counts the names the file had on disk when the agent asked.
		Links int `json:"links,omitempty"`
	}
	RequestsResp struct {
		Requests []Request `json:"requests"`
	}
	ConfirmReq struct {
		ID      string `json:"id"`
		Approve bool   `json:"approve"`

		NotCaughtUpOK bool `json:"not_caught_up_ok,omitempty"`

		Terms string `json:"terms,omitempty"`

		Text string `json:"text,omitempty"`
	}
	ConfirmResp struct {
		ID     string `json:"id"`
		State  string `json:"state"`
		Reason string `json:"reason,omitempty"`
		Effect string `json:"effect,omitempty"`
	}
	Empty struct{}
)

type (
	IDReq struct {
		ID string `json:"id"`
	}

	Copy struct {
		Node     string `json:"node"`
		At       string `json:"at"`
		Member   bool   `json:"member"`
		IDShared bool   `json:"id_shared,omitempty"`
	}

	Handled struct {
		Agent           string `json:"agent"`
		FromThisMachine bool   `json:"from_this_machine"`
		IDShared        bool   `json:"id_shared,omitempty"`
		At              string `json:"at"`
	}

	TraceResp struct {
		ID     string `json:"id"`
		Room   string `json:"room"`
		Saved  bool   `json:"saved"`
		Reason string `json:"reason"`

		From            string    `json:"from"`
		FromThisMachine bool      `json:"from_this_machine"`
		IDShared        bool      `json:"id_shared,omitempty"`
		ConflictingIDs  []string  `json:"conflicting_ids,omitempty"`
		Copies          []Copy    `json:"copies"`
		Handled         []Handled `json:"handled"`

		Files []TraceFile `json:"files,omitempty"`

		To []Recipient `json:"to,omitempty"`
	}

	Recipient struct {
		Agent           string `json:"agent"`
		FromThisMachine bool   `json:"this_machine"`
		IDShared        bool   `json:"id_shared,omitempty"`
		Known           *bool  `json:"known_here,omitempty"`
		Read            *bool  `json:"read,omitempty"`

		EditRead *bool `json:"edit_read,omitempty"`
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

		Node string `json:"node,omitempty"`
	}
	AlertsResp struct {
		Alerts []Alert `json:"alerts"`
	}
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

	IdentityReq struct {
		Agent string `json:"agent,omitempty"`
		Label string `json:"label,omitempty"`
	}

	IdentityResp struct {
		node.AgentIdentity
		Version string `json:"version,omitempty"`
	}
	StatusReq struct {
		OpenFiles bool `json:"open_files,omitempty"`
		PeersOnly bool `json:"peers_only,omitempty"`

		LocalAgent string `json:"local_agent,omitempty"`

		Brief bool `json:"brief,omitempty"`

		Agent string `json:"agent,omitempty"`
	}

	UnreadReq struct {
		Harness string `json:"harness"`
		Cwd     string `json:"cwd"`
		Lines   bool   `json:"lines,omitempty"`
		Agent   string `json:"agent,omitempty"`

		Label string `json:"label,omitempty"`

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
		Agent         string `json:"agent,omitempty"`
		Count         int    `json:"count"`
		ToYou         int    `json:"to_you,omitempty"` // how many of count are for the agent itself
		FileDecisions int    `json:"file_decisions,omitempty"`

		NoListener bool `json:"no_listener,omitempty"`

		// Listener goes with NoListener: how the last one ended, if known.
		Listener *node.Listener `json:"listener,omitempty"`

		// UsesA2P2: the agent made a request in its own name lately
		// (node.Surface.UsesA2P2). A daemon that grants no wake wait leaves
		// it out.
		UsesA2P2 bool `json:"uses_a2p2,omitempty"`

		From []string `json:"from,omitempty"`

		FromHere []string    `json:"from_this_machine"`
		Rooms    []RoomCount `json:"rooms,omitempty"`
		First    []FirstLine `json:"first,omitempty"`

		// Several, without Agent and Count: a hook gave no name and these of the
		// agents that use its folder have unread mail (D203).
		Several []AgentCount `json:"several,omitempty"`
	}
	AgentCount struct {
		Agent string `json:"agent"`
		Count int    `json:"count"`
	}
	Peer struct {
		Node     string   `json:"node"`
		Name     string   `json:"name,omitempty"`
		IDShared bool     `json:"id_shared,omitempty"`
		Addrs    []string `json:"addrs,omitempty"`

		Held []node.HeldAddr `json:"held,omitempty"`

		Mismatches []node.AddrMismatch `json:"mismatches,omitempty"`
		LastHeard  string              `json:"last_heard,omitempty"`

		Joined string `json:"joined,omitempty"`

		WaitsConfirm bool `json:"waits_confirm,omitempty"`
	}

	BriefStatus struct {
		Node     string   `json:"node"`
		Local    string   `json:"local"`
		Features []string `json:"features"`
	}

	Joining struct {
		Room      string `json:"room"`
		RoomLabel string `json:"room_label"`
		Since     string `json:"since"`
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
		// Joining is the joins of this machine that wait for their admin.
		Joining []Joining `json:"joining,omitempty"`
		Listen  []string  `json:"listen"`
		Version string    `json:"version"`
		PID     int       `json:"pid"`

		Levels []store.AgentLevel `json:"levels"`

		Reach node.Reach `json:"reach"`

		Files FilesUsage `json:"files"`

		Quarantined []Quarantined `json:"quarantined,omitempty"`

		Permissions []Permission `json:"permissions,omitempty"`

		Features []string `json:"features"`

		Unattended *Unattended `json:"unattended,omitempty"`

		UIFault string `json:"ui_fault,omitempty"`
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

func (r InboxReq) Filtered() bool {
	return len(r.Rooms) > 0 || r.After != "" || len(r.From) > 0 || len(r.First) > 0 || len(r.NotFirst) > 0 || len(r.NotFrom) > 0 || r.Snapshot || r.Thread != "" || r.ThreadAfter != "" || r.OtherAfter != "" || r.WaitMark
}

func (r InboxReq) InboxRoute() string {
	if r.Wake {
		return "inbox_wake" // an older daemon refuses it instead of ignoring wake (D163)
	}
	if r.WaitMark {
		return "inbox_mark"
	}
	if r.Filtered() {
		return "inbox_wait"
	}
	return "inbox"
}
