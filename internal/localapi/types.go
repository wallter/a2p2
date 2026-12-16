package localapi

// Request and response types for the local API. Every call is POST /v2/<name> (Prefix).

import (
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// ---- register, send and files ----

type (
	RegisterReq struct {
		Harness string `json:"harness"`
		Label   string `json:"label,omitempty"`
		Cwd     string `json:"cwd,omitempty"`
		// Unattended names the CLI command that acts as the person, or
		// gives the page's address (ui), with --person away from a
		// terminal or in an agent's shell; the daemon logs it. Older
		// daemons ignore it.
		Unattended   string `json:"unattended,omitempty"`
		WithFeatures bool   `json:"with_features,omitempty"`
	}
	RegisterResp struct {
		store.Agent
		Features []string `json:"features,omitzero"`
	}
	SendReq struct {
		Agent string `json:"agent"`
		Room  string `json:"room,omitempty"`
		Text  string `json:"text"`
		// Only nil selects the default audience. Preserve explicit empty lists.
		To         []string `json:"to,omitzero"`
		ReplyTo    string   `json:"reply_to,omitempty"`
		AskHandled bool     `json:"ask_handled,omitempty"`
		Replaces   string   `json:"replaces,omitempty"`
		Choices    []string `json:"choices,omitempty"`
		// Thread, with reply_to and no to: also address every agent that
		// has posted in the thread (the reply tool).
		Thread bool `json:"thread,omitempty"`
		// ReplyVersion: the version of reply_to's text the caller showed
		// (an entry's version). The reply is refused if the message has
		// newer text since. Requires ReplyTo and no Files. Older daemons ignore it.
		ReplyVersion string `json:"reply_version,omitempty"`
		// Files (1 to 8): absolute paths, or "sha384:<hex>" for a file of
		// the version replaced, kept by listing it again. With files
		// nothing is written: a request waits for this machine's person
		// and the answer is a SendFilesResp (PROTOCOL 10.6). With
		// replaces, no files means the replacement has none.
		Files []string `json:"files,omitzero"`
		// ClientRef (1 to 128 printable ASCII bytes) is the program's key
		// for this send, kept 30 days (D90): repeated with the same request
		// it returns the first send with already and writes nothing; with
		// another request it is refused. Not taken with files.
		ClientRef string `json:"client_ref,omitempty"`
	}
	// SendFilesResp is the answer to a send with files: state sent with the
	// message's id, or waiting for the person to decide the request (D102).
	// No size or hash of what was staged is told to the agent that asked.
	SendFilesResp struct {
		Request       string         `json:"request"`
		State         string         `json:"state"`
		Message       string         `json:"message,omitempty"`
		To            []string       `json:"to,omitempty"` // the addressees as resolved; absent for everyone
		NotRegistered []string       `json:"not_registered,omitempty"`
		Quiet         []QuietMachine `json:"quiet,omitempty"`
	}
	// FetchReq asks for the bytes of one file of a message this agent was
	// shown (PROTOCOL 10.6). wait_ms is at most 120,000.
	FetchReq struct {
		Agent   string `json:"agent"`
		Room    string `json:"room,omitempty"`
		SHA384  string `json:"sha384"`
		Message string `json:"message,omitempty"`
		WaitMS  int64  `json:"wait_ms,omitempty"`
	}
	// FetchResp: state is here (with path), partial, coming, fetching,
	// unavailable, gone (with reason) or too_large. The file at path is
	// data from another machine; a2p2 never opens it.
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
	// Holder is one member's last answer about a file, at the time this
	// machine observed it.
	Holder = node.FetchHolder
	// RoomFilesReq reads a room's files setting and, with mode (off, carry
	// or keep), first sets it: a person's decision, in no agent tool.
	RoomFilesReq struct {
		Room string `json:"room"`
		Mode string `json:"mode,omitempty"`
		Ask  *bool  `json:"ask,omitempty"` // ask the person before agents here send files into the room (D102)
	}
	// RoomFiles: held is the bytes the room's files take here (held,
	// partial, staged, copied and reserved), budget the room's limit.
	RoomFiles struct {
		Mode   string `json:"mode"`
		Held   int64  `json:"held"`
		Budget int64  `json:"budget"`
		// Ask: the person is asked before agents here send files into the
		// room; else only about a file that looks like a secret (D102).
		Ask bool `json:"ask"`
	}
	// FilesUsage is what files take on this machine, and its limit;
	// unknown counts files under blobs/ with a name a2p2 does not
	// generate, which the last start left alone.
	FilesUsage struct {
		Held    int64 `json:"held"`
		Budget  int64 `json:"budget"`
		Unknown int64 `json:"unknown,omitempty"`
		// UnknownBytes is the total size of those files.
		UnknownBytes int64 `json:"unknown_bytes,omitempty"`
	}
	// SendResp: to is the message's addressees as written, empty for
	// everyone (and for a replace or withdraw, which keep the original's).
	SendResp struct {
		ID string `json:"id"`
		// Message is the message's id: for a replace or withdraw the id
		// the message keeps, which readers see and later commands name;
		// for a new message, the same as id.
		Message   string   `json:"message"`
		Room      string   `json:"room"`
		RoomLabel string   `json:"room_label"`
		To        []string `json:"to,omitempty"`
		// ToOmitted: thread participants left out at the addressee limit.
		ToOmitted int `json:"to_omitted,omitempty"`
		// NotRegistered: addressees on this machine that have not
		// registered yet; each reads the message when it does.
		NotRegistered []string `json:"not_registered,omitempty"`
		// OnlyMachine: this machine is the only member of the room, so
		// no other machine fetches the message.
		OnlyMachine bool `json:"only_machine,omitempty"`
		// Already: a send with this client_ref was made before and this
		// is its message; nothing was written now (D90).
		Already bool `json:"already,omitempty"`
		// Quiet: machines of the addressees not heard from for
		// node.QuietAfter; the message waits for them (D96).
		Quiet []QuietMachine `json:"quiet,omitempty"`
	}
	// QuietMachine is a machine, by its id as entries show it, and when
	// it was last heard from (absent: never).
	QuietMachine struct {
		Machine   string `json:"machine"`
		LastHeard string `json:"last_heard,omitempty"`
	}
)

// ---- reading: inbox, threads, history, confirmations, acks and levels ----

type (
	InboxReq struct {
		Agent  string `json:"agent"`
		Room   string `json:"room,omitempty"`
		Limit  int    `json:"limit,omitempty"`
		WaitMS int64  `json:"wait_ms,omitempty"`
		// MaxBytes (512 to 32,000; 0: none): the MCP inbox tool's result
		// for this answer stays within that many bytes.
		// The entries returned, oldest first, are what fits; the rest is
		// not returned and keeps no receipt; an oldest entry that fits no
		// budget comes with its text cut (text_cut). Level, when given:
		// the call first sets the agent's level in room, or every room,
		// as level does, and lists them in levels; a call refused for its
		// budget sets nothing (D70).
		MaxBytes int    `json:"max_bytes,omitempty"`
		Level    string `json:"level,omitempty"`
		// CompactPreviews: the reader runs ToolInbox.CompactPreviews
		// before encoding, so only the first copy costs space (D151).
		CompactPreviews bool `json:"compact_previews,omitempty"`
		// Ceiling (max_bytes to 32,000; 0: 32,000): the most any read
		// of this caller holds, for an MCP server whose harness shows less
		// inline (D74). An oldest entry is cut at it rather than at 32,000;
		// one whose fields besides its text pass it comes alone with no
		// text.
		Ceiling int `json:"ceiling,omitempty"`
		// After, From and First (D117): only messages after this message,
		// from these authors (label or label@machine), or whose first word
		// is one of these, count and are shown; a message they reject stays
		// unread and never ends a wait. Thread: a message of a thread to
		// watch; a wait also ends on a new message there (thread_new), and
		// the entries returned are only counted: no receipt is kept.
		After  string   `json:"after,omitempty"`
		From   []string `json:"from,omitempty"`
		First  []string `json:"first,omitempty"`
		Thread string   `json:"thread,omitempty"`
		// ThreadAfter: with thread and no after, "new" is measured from
		// this message, or from nothing ("none"): the thread_head of the
		// first answer, so that the baseline is fixed when the wait begins.
		ThreadAfter string `json:"thread_after,omitempty"`
		// OtherAfter: with thread, other unread mail ends the wait only
		// when it is after this message, or any does ("none"): the
		// other_head of the first answer.
		OtherAfter string `json:"other_after,omitempty"`
		// WaitMark (D118, a2p2 wait): count only messages an earlier wait
		// has not reported; the answer is unread and newest, with no
		// entries, and the request takes no limit,
		// max_bytes, ceiling or after. Marks nothing seen, keeps no receipt,
		// and goes to the inbox_mark route.
		WaitMark bool `json:"wait_mark,omitempty"`
		// SignalOnly requests a marked wait without a message preview.
		SignalOnly bool  `json:"signal_only,omitempty"`
		GroupMS    int64 `json:"group_ms,omitempty"` // remaining overlap window for a watch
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
		FromThisMachine bool     `json:"from_this_machine"`
		IDShared        bool     `json:"id_shared,omitempty"`
		AuthorRemoved   bool     `json:"author_removed,omitempty"`
		To              []string `json:"to,omitempty"`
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
		State  string `json:"state"`
	}
	// Wait is one stream the inbox is still fetching. Only how many there
	// are is read (InboxResp.Waiting), so it carries nothing of its own.
	Wait      struct{}
	InboxResp struct {
		Entries []Entry `json:"entries"`
		Waiting []Wait  `json:"waiting"`
		// More: the entries held at the look that the limit or max_bytes
		// left out; they stay unread with no receipt, and the next call
		// offers them. Levels: the rooms whose level the call set
		// (InboxReq.Level).
		More       int    `json:"more,omitempty"`
		ThreadNew  bool   `json:"thread_new,omitempty"`  // InboxReq.Thread holds a new message
		ThreadHead string `json:"thread_head,omitempty"` // with InboxReq.Thread: the baseline, a message id or "none"
		OtherNew   bool   `json:"other_new,omitempty"`   // with InboxReq.Thread: other mail arrived after the wait began
		OtherHead  string `json:"other_head,omitempty"`  // with InboxReq.Thread: where "arrived after" is measured from, a message id or "none"
		// ThreadEntries: with InboxReq.Thread, the thread view as of this
		// answer; thread_new is settled by it.
		ThreadEntries []Entry     `json:"thread_entries,omitempty"`
		SignalOnly    bool        `json:"signal_only,omitempty"`
		Batch         string      `json:"batch,omitempty"` // positive signal fingerprint (D129)
		Overlap       bool        `json:"overlap,omitempty"`
		Newest        *Entry      `json:"newest,omitempty"` // with WaitMark: the newest message reported (text cut to a line)
		Unread        int         `json:"unread,omitempty"` // with WaitMark: how many messages it reports; no entries
		Mark          string      `json:"mark,omitempty"`   // with WaitMark: commits the report
		Levels        []RoomLevel `json:"levels,omitempty"`
		// Earlier: with no entries, a label registered a few minutes ago
		// and the room holding earlier messages: how many (at most
		// node.MaxEarlier a room), which the agent never receives
		// (node.Surface.Inbox, F4).
		Earlier int `json:"earlier,omitempty"`
		// EarlierRooms: with earlier and every room read, where the
		// messages are: the rooms holding them, most first, at most 3,
		// each with its label as shown (node.Surface.Inbox, D109).
		EarlierRooms []EarlierRoom `json:"earlier_rooms,omitempty"`
	}
	// EarlierRoom is one room's count of a new label's earlier messages,
	// with the room's label as shown.
	EarlierRoom struct {
		Label  string `json:"label"`
		Select string `json:"select"` // what a command names it by (node.EarlierRoom)
		Count  int    `json:"count"`
	}
	Entries struct {
		Entries []Entry `json:"entries"`
	}
	// MarkResp answers inbox_mark. SignalOnly acknowledges the caller's
	// request to skip the preview, so missing data cannot look like a signal.
	MarkResp struct {
		Unread     int    `json:"unread"`
		SignalOnly bool   `json:"signal_only,omitempty"`
		Batch      string `json:"batch,omitempty"`
		Overlap    bool   `json:"overlap,omitempty"`
		Newest     *Entry `json:"newest"`         // null on timeout or signal-only waits
		Mark       string `json:"mark,omitempty"` // commits the report: inbox_mark_commit
	}
	// MarkCommitReq commits the report a marked wait printed (D118).
	MarkCommitReq struct {
		Agent string `json:"agent"`
		Mark  string `json:"mark"`
	}
	// MarkCommitResp preserves the empty success reply of older daemons.
	MarkCommitResp struct {
		Unconfirmed bool `json:"unconfirmed,omitempty"`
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
		Next    *InboxReq   `json:"next,omitempty"`
	}
	SeenResult struct {
		Key string `json:"key"`
		OK  bool   `json:"ok"`
	}
	SeenResp struct {
		// With Next, return only the confirmed count and leave Results empty.
		Results   []SeenResult `json:"results"`
		Confirmed int          `json:"confirmed,omitempty"`
		Next      *InboxResp   `json:"next,omitempty"`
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

// ---- rooms: creating, inviting, joining, changing members and listing ----

type (
	RoomReq struct {
		Room string `json:"room"`
	}
	InviteReq struct {
		Room    string `json:"room"`
		History bool   `json:"history,omitempty"`
		Role    string `json:"role,omitempty"`
		// Make: a label that names no room here becomes a new room.
		Make bool `json:"make,omitempty"`
	}
	InviteResp struct {
		Token   string `json:"token"`
		Expires string `json:"expires"`
		Room    string `json:"room"`
		Made    bool   `json:"made,omitempty"` // the room is new
	}
	JoinReq struct {
		Token string `json:"token"`
	}
	JoinRoom struct {
		ID    string `json:"id"`
		Label string `json:"label"`
	}
	// PreviewResp is the previewed answer of PROTOCOL 5.3, with the
	// preview's id, which accept must name.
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
	// ChangeResp: room/admin and room/remove raise a request for a person
	// (P3); confirm signs it.
	ChangeResp struct {
		Request string  `json:"request"`
		Terms   Request `json:"terms"`
	}
	RoomListReq struct {
		Room string `json:"room,omitempty"`
	}
	// Member: id_shared, another machine known here has the same short
	// id (the first 8 hex characters of node), so ids name it in full.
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
		// Record conflicts appear only on a named room/list request.
		Conflicts     []RecordConflict `json:"record_conflicts,omitempty"`
		MoreConflicts bool             `json:"more_record_conflicts,omitempty"`
		// Waiting is the number of requests in this room waiting for this
		// machine's person.
		Waiting int `json:"waiting"`
		// MayBeRemoved: every other member has kept refusing this machine
		// as not a member (node.MaybeRemovedAfter); a display rule only.
		MayBeRemoved bool `json:"may_be_removed,omitempty"`
		// Note is a remark beside a room just created (room/create only).
		Note string `json:"note,omitempty"`
		// Agents are the agents of members seen writing here, newest
		// first (status only).
		Agents []Writer `json:"agents,omitempty"`
		// Files is the room's files setting and use (status only).
		Files *RoomFiles `json:"files,omitempty"`
		// RecordForks is how many positions of this room's record streams
		// hold fork evidence: a second, different record an author signed
		// at a position it already held, refused and kept (status only).
		RecordForks int `json:"record_forks,omitempty"`
	}
	Writer struct {
		Agent    string `json:"agent"`
		LastSeen string `json:"last_seen"`
		// Listening: an agent of this machine with an inbox wait open (D117).
		Listening bool `json:"listening,omitempty"`
	}
	RoomsResp struct {
		Rooms []Room `json:"rooms"`
	}
)

// ---- requests and confirmation ----

type (
	// Request is a decision waiting for (or taken by) this machine's
	// person, every term its own field. Node is the full node id and
	// Fingerprint the same grouped for reading; a script compares the
	// fingerprint against the machine it joins (scripts/chaos).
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
		NameFrom string `json:"name_from,omitempty"`
		Deadline string `json:"deadline,omitempty"`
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
		ID     string `json:"id"`
		State  string `json:"state"`
		Reason string `json:"reason,omitempty"`
		Effect string `json:"effect,omitempty"`
	}
	Empty struct{}
)

// ---- trace and alerts ----

type (
	IDReq struct {
		ID string `json:"id"`
	}
	// Copy: machine node showed this one, at the time at (this machine's
	// observation), that it holds the author's stream up to the message's
	// position; it does not tell forks apart. Member is membership now.
	Copy struct {
		Node     string `json:"node"`
		At       string `json:"at"`
		Member   bool   `json:"member"`
		IDShared bool   `json:"id_shared,omitempty"`
	}
	// Handled: at is when the report was written, as its author signed it.
	// agent is written as entries write from.
	Handled struct {
		Agent           string `json:"agent"`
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
		// From, from_this_machine and id_shared: the message's author,
		// as an entry gives them (D65).
		From            string    `json:"from"`
		FromThisMachine bool      `json:"from_this_machine"`
		IDShared        bool      `json:"id_shared,omitempty"`
		ConflictingIDs  []string  `json:"conflicting_ids,omitempty"`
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
		FromThisMachine bool   `json:"this_machine"`
		IDShared        bool   `json:"id_shared,omitempty"`
		Known           *bool  `json:"known_here,omitempty"`
		Read            *bool  `json:"read,omitempty"`
		// EditRead requires an exact receipt for a live edit at a registered local label.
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
		// Node is the peer a network alert is about.
		Node string `json:"node,omitempty"`
	}
	AlertsResp struct {
		Alerts []Alert `json:"alerts"`
	}
)

// ---- machine state: status, networking, unread and page ----

type (
	// NetReq is a person's networking decision: state off, outbound or
	// on, and with on the address to listen on. It has the authority of
	// confirm; no agent tool or hook sends it.
	NetReq struct {
		State  string `json:"state"`
		Listen string `json:"listen,omitempty"`
	}
	// Network is a networking decision. In status it is the latest one;
	// Applied and Reason are set only when what runs differs from it: the
	// state in effect (outbound when on cannot listen) and why. NetResp is
	// the decision recorded; the daemon applies it at once, without a
	// restart.
	Network struct {
		State   string `json:"state"`
		Listen  string `json:"listen,omitempty"`
		Request string `json:"request,omitempty"`
		// IPv4Only: a decision from before IPv6 (DESIGN 11): IPv4 only until decided again.
		IPv4Only bool   `json:"ipv4_only,omitempty"`
		Applied  string `json:"applied,omitempty"`
		Reason   string `json:"reason,omitempty"`
	}
	NetResp struct {
		Network
	}
	// IdentityReq names the caller by Agent (counts as activity) or
	// a mailbox to inspect by Label (no activity, D125).
	IdentityReq struct {
		Agent string `json:"agent,omitempty"`
		Label string `json:"label,omitempty"`
	}
	// IdentityResp keeps the daemon build alongside the node snapshot.
	IdentityResp struct {
		node.AgentIdentity
		Version string `json:"version,omitempty"`
	}
	StatusReq struct {
		OpenFiles bool `json:"open_files,omitempty"` // sample daemon descriptors for doctor only
		PeersOnly bool `json:"peers_only,omitempty"`
		// LocalAgent selects an exact registration, independent of Agent.
		LocalAgent string `json:"local_agent,omitempty"`
		// Brief asks for just the identifiers and API features, all in memory.
		Brief bool `json:"brief,omitempty"`
		// Agent is the caller, when it is an agent: the call counts as its
		// activity (D77).
		Agent string `json:"agent,omitempty"`
	}
	// UnreadReq is what a harness hook knows about itself; Lines asks for
	// first lines too (U4).
	// An agent's tools name the agent instead.
	UnreadReq struct {
		Harness string `json:"harness"`
		Cwd     string `json:"cwd"`
		Lines   bool   `json:"lines,omitempty"`
		Agent   string `json:"agent,omitempty"`
		// Label is the hook's session name (A2P2_NAME), when it has one:
		// the hook then finds the agent of that label (issue 9).
		Label string `json:"label,omitempty"`
		// Room: only this room (label or id).
		Room string `json:"room,omitempty"`
	}
	RoomCount struct {
		Room  string `json:"room"`
		Label string `json:"label"`
		Count int    `json:"count"`
	}
	FirstLine struct {
		ID   string `json:"id"`
		Room string `json:"room"`
		From string `json:"from"`
		// ChangedBy, Edited: as on an entry; the line is changed_by's text
		// when it is set (D65).
		ChangedBy       string `json:"changed_by,omitempty"`
		Edited          bool   `json:"edited,omitempty"`
		FromThisMachine bool   `json:"from_this_machine"`
		IDShared        bool   `json:"id_shared,omitempty"`
		IDsFull         bool   `json:"ids_full,omitempty"`
		Line            string `json:"line"`
	}
	// Unread is counts and sender labels, and first lines only when asked.
	// It never marks anything seen.
	Unread struct {
		Agent         string `json:"agent,omitempty"` // empty: no agent matches this hook
		Count         int    `json:"count"`
		FileDecisions int    `json:"file_decisions,omitempty"` // included in Count
		// From: the writers of what the entries show, the editor of a
		// message another agent of its machine changed (node.Entry.Writer).
		From []string `json:"from,omitempty"`
		// FromHere: the ids in from whose author is this machine, by the
		// full key (D65); always a list, so a hook can tell a daemon
		// before this field (none) from one with no such id.
		FromHere []string    `json:"from_this_machine"`
		Rooms    []RoomCount `json:"rooms,omitempty"`
		First    []FirstLine `json:"first,omitempty"`
	}
	Peer struct {
		Node     string   `json:"node"`
		Name     string   `json:"name,omitempty"`
		IDShared bool     `json:"id_shared,omitempty"`
		Addrs    []string `json:"addrs,omitempty"`
		// Held is the addresses among addrs that are kept but not
		// dialled, each with why (D71): stored by an earlier version, or
		// refused by the address rule.
		Held      []node.HeldAddr `json:"held,omitempty"`
		LastHeard string          `json:"last_heard,omitempty"`
		// Joined is when the machine was admitted into one of this
		// machine's rooms (node.PeerView.Joined), for one this machine
		// has not heard from yet: status says when it joined instead of
		// saying it is not answering (D109).
		Joined string `json:"joined,omitempty"`
		// WaitsConfirm: a join from this machine waits for this machine's
		// person (a2p2 confirm); it wants to be admitted or to rejoin.
		WaitsConfirm bool `json:"waits_confirm,omitempty"`
	}
	// BriefStatus is the subset of Status needed by connection and feature
	// checks. Older daemons send full status, which decodes into it too.
	BriefStatus struct {
		Node     string   `json:"node"`
		Local    string   `json:"local"`
		Features []string `json:"features"`
	}
	// OpenFiles is a snapshot of daemon descriptor use and the soft limit.
	// When exhausted, the count could not be sampled.
	OpenFiles struct {
		Used      uint64 `json:"used,omitempty"`
		Limit     uint64 `json:"limit"`
		Exhausted string `json:"exhausted,omitempty"` // process or system
	}
	Status struct {
		OpenFiles *OpenFiles `json:"open_files,omitempty"`
		Node      string     `json:"node"`
		Name      string     `json:"name"`
		Human     string     `json:"human"`
		Local     string     `json:"local"`
		// IDShared: another machine known here has this machine's short
		// id, so human and this machine's agents in entries name it in full.
		IDShared      bool          `json:"id_shared,omitempty"`
		Rooms         []Room        `json:"rooms"`
		Agents        []store.Agent `json:"agents"`
		AgentsOmitted int           `json:"agents_omitted,omitempty"`
		Peers         []Peer        `json:"peers"`
		Network       Network       `json:"network"`
		Waiting       int           `json:"waiting"` // requests waiting for this machine's person
		Listen        []string      `json:"listen"`  // addresses other machines can dial; empty: no listener
		Version       string        `json:"version"`
		PID           int           `json:"pid"`
		// Levels are the local agents' reading levels other than the
		// default: an agent and room not listed is at "all".
		Levels []store.AgentLevel `json:"levels"`
		// Reach is whether other members can reach this machine (yes, no
		// or unknown), checked by asking them to dial back (PROTOCOL 4.7).
		Reach node.Reach `json:"reach"`
		// Files is what attachments take on this machine (each room's is
		// in its files).
		Files FilesUsage `json:"files"`
		// Quarantined are the rooms set aside because their stored log
		// does not load in this version: not served or pulled, nothing
		// deleted. Absent when there are none.
		Quarantined []Quarantined `json:"quarantined,omitempty"`
		// Permissions are the setup permissions open now and those that
		// ended and were not dismissed since (D98).
		Permissions []Permission `json:"permissions,omitempty"`
		// Features are what this daemon does beyond the first release of
		// its API version (D91), for a program to check before it asks:
		// send_client_ref (D90).
		Features []string `json:"features"`
		// Unattended counts the CLI's uses of --person away from a
		// terminal or in an agent's shell since the daemon started.
		// Absent when there were none.
		Unattended *Unattended `json:"unattended,omitempty"`
		// UIFault is why the page is off: the daemon could not listen on
		// any address for it and runs without the page; the ui call is
		// refused with the reason. Absent when the page serves.
		UIFault string `json:"ui_fault,omitempty"`
	}
	// Unattended is how often the person's identity was taken with
	// --person where no person was seen typing, the last time and the
	// command then. Kept in the daemon's memory only.
	Unattended struct {
		Count   int    `json:"count"`
		Last    string `json:"last"`
		Command string `json:"command"`
	}
	// Quarantined is one room set aside (node.Quarantine).
	Quarantined struct {
		ID     string `json:"id"`
		Label  string `json:"label"`
		Reason string `json:"reason"`
	}
	// UIResp is the page's address with a new one-time code (call ui,
	// internal/web session.go). Only this call makes a code: status
	// carries none, so its answer is safe in an agent's transcript.
	UIResp struct {
		URL string `json:"url"`
	}
)

// Filtered reports whether r asks for anything of D117: after, from, first
// or a thread watch. Such a request goes to the inbox_wait route.
func (r InboxReq) Filtered() bool {
	return r.After != "" || len(r.From) > 0 || len(r.First) > 0 || r.Thread != "" || r.ThreadAfter != "" || r.OtherAfter != "" || r.WaitMark
}

// InboxRoute is the call that carries r: inbox_mark for a marked wait
// (D118), inbox_wait for a filtered one.
func (r InboxReq) InboxRoute() string {
	if r.WaitMark {
		return "inbox_mark" // its own route: a daemon without wait_mark refuses it (404)
	}
	if r.Filtered() {
		return "inbox_wait"
	}
	return "inbox"
}
