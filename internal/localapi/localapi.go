// Package localapi is the daemon's API for processes on the same machine:
// JSON over HTTP over a Unix socket (PROTOCOL section 7). Access to
// the socket is the only credential; see "Trust and access" in SECURITY.md.
// Every call is one call into node.Surface.
package localapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// maxBody bounds a request body.
const maxBody = 256 << 10

// Time renders a time as PROTOCOL section 0 does; zero is empty.
func Time(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

// Requests and responses. Every call is POST /v2/<name> (Prefix).
type (
	RegisterReq struct {
		Harness string `json:"harness"`
		Label   string `json:"label,omitempty"`
		Cwd     string `json:"cwd,omitempty"`
		// Unattended names the CLI command that acts as the person, or
		// gives the page's address (ui), with --person away from a
		// terminal or in an agent's shell; the daemon logs it. Older
		// daemons ignore it.
		Unattended string `json:"unattended,omitempty"`
	}
	SendReq struct {
		Agent      string   `json:"agent"`
		Room       string   `json:"room,omitempty"`
		Text       string   `json:"text"`
		To         []string `json:"to,omitempty"`
		ReplyTo    string   `json:"reply_to,omitempty"`
		AskHandled bool     `json:"ask_handled,omitempty"`
		Replaces   string   `json:"replaces,omitempty"`
		Choices    []string `json:"choices,omitempty"`
		// Thread, with reply_to and no to: also address every agent that
		// has posted in the thread (the reply tool).
		Thread bool `json:"thread,omitempty"`
		// ReplyVersion: the version of reply_to's text the caller showed
		// (an entry's version). The reply is refused if the message has
		// newer text since. Older daemons ignore it.
		ReplyVersion string `json:"reply_version,omitempty"`
		// Files (1 to 8): absolute paths, or "sha384:<hex>" for a file of
		// the version replaced, kept by listing it again. With files
		// nothing is written: a request waits for this machine's person
		// and the answer is a SendFilesResp (PROTOCOL 10.6). With
		// replaces, no files means the replacement has none.
		Files []string `json:"files,omitempty"`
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
		Request string `json:"request"`
		State   string `json:"state"`
		Message string `json:"message,omitempty"`
	}
	// FileInfo is one file of a send or a message.
	FileInfo struct {
		Name   string `json:"name"`
		Size   int64  `json:"size"`
		SHA384 string `json:"sha384"`
		Type   string `json:"type,omitempty"`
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
		State   string   `json:"state"`
		Room    string   `json:"room,omitempty"`
		Message string   `json:"message,omitempty"`
		Name    string   `json:"name,omitempty"`
		Path    string   `json:"path,omitempty"`
		Size    int64    `json:"size"`
		Have    int64    `json:"have,omitempty"`
		From    string   `json:"from,omitempty"`
		Reason  string   `json:"reason,omitempty"`
		Holders []Holder `json:"holders,omitempty"`
	}
	// Holder is one member's last answer about a file, at the time this
	// machine observed it.
	Holder struct {
		Node   string `json:"node"`
		At     string `json:"at"`
		Answer string `json:"answer"`
	}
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
		Room   string `json:"room"`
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
		ID        string   `json:"id"`
		Room      string   `json:"room"`
		RoomLabel string   `json:"room_label"`
		Created   string   `json:"created"`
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
		// offers them. MaxBytes: the budget applied, as asked (absent
		// from a daemon of 0.2.3 or earlier, which ignores it). Levels: the
		// rooms whose level the call set (InboxReq.Level).
		More     int         `json:"more,omitempty"`
		MaxBytes int         `json:"max_bytes,omitempty"`
		Levels   []RoomLevel `json:"levels,omitempty"`
		// Ceiling: the ceiling applied, as asked (InboxReq.Ceiling).
		Ceiling int `json:"ceiling,omitempty"`
		// SeenToken: this page was measured with room for a seen token
		// (ToolInbox.Seen, D76), so the shim may hold its confirmation
		// until the model passes the token back. Absent from a daemon
		// before inbox_seen, whose page the shim confirms as returned.
		SeenToken bool `json:"seen_token,omitempty"`
		// Earlier: with no entries, a label registered a few minutes ago
		// and the room holding earlier messages: how many (at most
		// node.MaxEarlier a room), which the agent never receives
		// (node.Surface.Inbox, F4). Absent from an older daemon.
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
	// paged the same way. It marks nothing seen.
	HistoryReq struct {
		Room    string `json:"room,omitempty"`
		Before  string `json:"before,omitempty"`
		Limit   int    `json:"limit,omitempty"`
		Agent   string `json:"agent,omitempty"`
		Skipped bool   `json:"skipped,omitempty"`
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
		// ShortCode is the short code a join request came through, as a
		// person reads it (K7Q-4MX); empty for a long invite.
		ShortCode string `json:"short_code,omitempty"`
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
	RoomReq struct {
		Room string `json:"room"`
	}
	InviteReq struct {
		Room    string `json:"room"`
		History bool   `json:"history,omitempty"`
		Role    string `json:"role,omitempty"`
	}
	InviteResp struct {
		Token   string `json:"token"`
		Expires string `json:"expires"`
		Room    string `json:"room"`
	}
	JoinReq struct {
		Token string `json:"token"`
		// Links: the person was shown the invite's link URLs and typed
		// yes to their use (a2p2 join asks); without it they are left out
		// of the join (D81).
		Links bool `json:"links,omitempty"`
	}
	// InviteShortResp is a short invite (DESIGN 7): the code a person
	// reads out, and when it and its invite expire. The long token is
	// never given: a person types the code.
	InviteShortResp struct {
		Code        string `json:"code"`
		CodeExpires string `json:"code_expires"`
		Expires     string `json:"expires"`
		Room        string `json:"room"`
	}
	CodeReq struct {
		Code string `json:"code"`
	}
	// ResolveShortReq names a code and, optionally, the host[:port] of
	// the machine to resolve it at (a2p2 join CODE@host).
	ResolveShortReq struct {
		Code string `json:"code"`
		At   string `json:"at,omitempty"`
	}
	// ResolveShortResp is the long token the code stands for, for the CLI
	// to preview and accept; the CLI never prints it.
	ResolveShortResp struct {
		Token string `json:"token"`
	}
	JoinRoom struct {
		ID     string `json:"id"`
		Label  string `json:"label"`
		Create string `json:"create"`
	}
	// PreviewResp is the previewed answer of PROTOCOL 5.3, with the
	// preview's id, which accept must name.
	PreviewResp struct {
		State   string   `json:"state"`
		Room    JoinRoom `json:"room"`
		Role    string   `json:"role"`
		History bool     `json:"history"`
		Member  bool     `json:"member"`
		Admin   string   `json:"admin"`
		// AdminName is the name the admin machine gave itself: display
		// only, shown beside its fingerprint.
		AdminName string `json:"admin_name,omitempty"`
		Expires   string `json:"expires"`
		Preview   string `json:"preview"`
	}
	AcceptReq struct {
		Token   string `json:"token"`
		Preview string `json:"preview"`
		WaitMS  int64  `json:"wait_ms,omitempty"`
		// Links as the preview was asked with them.
		Links bool `json:"links,omitempty"`
	}
	AcceptResp struct {
		State   string `json:"state"`
		Room    string `json:"room,omitempty"`
		Reason  string `json:"reason,omitempty"`
		Role    string `json:"role,omitempty"`
		History bool   `json:"history,omitempty"`
		Note    string `json:"note,omitempty"`
	}
	MemberReq struct {
		Room string `json:"room"`
		Node string `json:"node"`
	}
	// ChangeResp: room/admin and room/remove raise a request for a person
	// (P3); confirm signs it.
	ChangeResp struct {
		Request string  `json:"request"`
		State   string  `json:"state"`
		Text    string  `json:"text"`
		Terms   Request `json:"terms"`
	}
	// NetReq is a person's networking decision: state off, outbound or
	// on, and with on the address to listen on. It has the authority of
	// confirm; no agent tool or hook sends it.
	NetReq struct {
		State  string `json:"state"`
		Listen string `json:"listen,omitempty"`
		// MapPort is refused: port mapping was removed (D88). Kept so that
		// an earlier client asking for it is told, not silently given a
		// decision without it.
		MapPort bool `json:"map_port,omitempty"`
		// Proxy, with outbound: the HTTP proxy peer dials go through,
		// http://host:port without credentials; NoProxy what is dialled
		// directly (D80). ProxyCredentials, user:password as in a URL, go
		// to the proxy-credentials file and never into the decision.
		Proxy            string `json:"proxy,omitempty"`
		NoProxy          string `json:"no_proxy,omitempty"`
		ProxyCredentials string `json:"proxy_credentials,omitempty"`
		// Link, LinkOnly, with outbound: the inspectable link (D81).
		Link     bool `json:"link,omitempty"`
		LinkOnly bool `json:"link_only,omitempty"`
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
		// MapPortRemoved: with on, the decision also asked for port
		// mapping, which this version does not do (D88,
		// node.MapPortRemovedText).
		MapPortRemoved bool `json:"map_port_removed,omitempty"`
		// IPv4Only: a decision from before IPv6 (DESIGN 11): IPv4 only until decided again.
		IPv4Only bool `json:"ipv4_only,omitempty"`
		// Proxy (never with credentials), NoProxy, Link and LinkOnly as
		// decided (D80, D81); ProxyAuth: the proxy has credentials, kept
		// apart and never shown.
		Proxy     string `json:"proxy,omitempty"`
		NoProxy   string `json:"no_proxy,omitempty"`
		ProxyAuth bool   `json:"proxy_auth,omitempty"`
		Link      bool   `json:"link,omitempty"`
		LinkOnly  bool   `json:"link_only,omitempty"`
		Applied   string `json:"applied,omitempty"`
		Reason    string `json:"reason,omitempty"`
	}
	NetResp struct {
		Network
		Text    string `json:"text"`
		Applies string `json:"applies"`
	}
	StatusReq struct {
		// Agent is the caller, when it is an agent: the call counts as its
		// activity (D77).
		Agent string `json:"agent,omitempty"`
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
		Entry  string `json:"entry"`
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
		Author  string    `json:"author"`
		Seq     int64     `json:"seq"`
		Entries [2]string `json:"entries"`
		Open    bool      `json:"open,omitempty"`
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
	}
	RoomsResp struct {
		Rooms []Room `json:"rooms"`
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
		RelayedBy       string `json:"relayed_by,omitempty"` // as on an entry (D95)
		IDShared        bool   `json:"id_shared,omitempty"`
		IDsFull         bool   `json:"ids_full,omitempty"`
		Line            string `json:"line"`
	}
	// Unread is counts and sender labels, and first lines only when asked.
	// It never marks anything seen.
	Unread struct {
		Agent string `json:"agent,omitempty"` // empty: no agent matches this hook
		Count int    `json:"count"`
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
		Rooms    []string `json:"rooms"`
		Addrs    []string `json:"addrs,omitempty"`
		// Held is the addresses among addrs that are kept but not
		// dialled, each with why (D71): stored by an earlier version, or
		// refused by the address rule.
		Held      []node.HeldAddr `json:"held,omitempty"`
		LastHeard string          `json:"last_heard,omitempty"`
		// Links are its link URLs a person gave; Offered those listed by
		// it or another member, held and never dialled until a person
		// adds one to link_peers in config.json (D81).
		Links   []string `json:"links,omitempty"`
		Offered []string `json:"offered,omitempty"`
		// Transport is its transport (pinned, link, link (fallback)) and,
		// apart, its reachability, while networking is not off.
		Transport *Transport `json:"transport,omitempty"`
	}
	// Transport is a peer's transport and reachability.
	Transport struct {
		Transport        string `json:"transport"`
		FallbackSince    string `json:"fallback_since,omitempty"`
		Verified         string `json:"verified,omitempty"`
		VerifiedVia      string `json:"verified_via,omitempty"`
		Failure          string `json:"failure,omitempty"`
		FailedAt         string `json:"failed_at,omitempty"`
		UnreachableSince string `json:"unreachable_since,omitempty"`
	}
	Status struct {
		Node  string `json:"node"`
		Name  string `json:"name"`
		Human string `json:"human"`
		Local string `json:"local"`
		// IDShared: another machine known here has this machine's short
		// id, so human and this machine's agents in entries name it in full.
		IDShared bool          `json:"id_shared,omitempty"`
		Rooms    []Room        `json:"rooms"`
		Agents   []store.Agent `json:"agents"`
		Peers    []Peer        `json:"peers"`
		Network  Network       `json:"network"`
		Waiting  int           `json:"waiting"` // requests waiting for this machine's person
		Listen   []string      `json:"listen"`  // addresses other machines can dial; empty: no listener
		Version  string        `json:"version"`
		PID      int           `json:"pid"`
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
	Empty struct{}
	// UIResp is the page's address with a new one-time code (call ui,
	// internal/web session.go). Only this call makes a code: status
	// carries none, so its answer is safe in an agent's transcript.
	UIResp struct {
		URL string `json:"url"`
	}
)

// Info is daemon-level state the API reports but does not own.
type Info struct {
	Version string
	// UIURL gives the page's address with a new one-time code; nil when
	// the daemon serves no page. UIFault then says why the page is off,
	// when the daemon could not listen for it: the ui call is refused
	// with the reason, and status carries it.
	UIURL   func() string
	UIFault string
	PID     int
	Stop    func() // asks the daemon to shut down
	// Uses keeps the count of unattended --person uses; the daemon makes
	// one for its process, so it outlives a run. Nil: Handler makes one.
	Uses *PersonUses
}

// PersonUses counts the uses of --person away from a terminal or in an
// agent's shell, in memory.
type PersonUses struct {
	mu   sync.Mutex
	last Unattended
}

func (p *PersonUses) add(command string, at time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last = Unattended{Count: p.last.Count + 1, Last: Time(at), Command: command}
}

func (p *PersonUses) get() *Unattended {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.last.Count == 0 {
		return nil
	}
	u := p.last
	return &u
}

// apiError is every refusal: the sentence, a code from node.ErrorCodes and
// whether repeating the same call later may succeed (PROTOCOL 7).
type apiError struct {
	Error     string `json:"error"`
	Code      string `json:"code"`
	Retryable bool   `json:"retryable"`
}

// DaemonStoppedText is the answer to a call, usually a wait, that the
// daemon stopping or restarting cut short.
const DaemonStoppedText = "the a2p2 daemon stopped while waiting; run the command again"

func refusal(msg, code string) apiError { return apiError{msg, code, node.Retryable(code)} }

// route is the mux a handler is added to, with what it does for a request
// that names an agent: the call is the agent's activity (D77).
type route struct {
	*http.ServeMux
	active func(agent string)
}

// agentOf is the value of req's string field Agent, if it has one.
func agentOf(req any) string {
	v := reflect.ValueOf(req)
	if v.Kind() != reflect.Struct {
		return ""
	}
	if f := v.FieldByName("Agent"); f.IsValid() && f.Kind() == reflect.String {
		return f.String()
	}
	return ""
}

func handle[Req, Resp any](mux *route, name string, fn func(context.Context, Req) (Resp, error)) {
	mux.HandleFunc("POST "+Prefix+name, func(w http.ResponseWriter, r *http.Request) {
		var req Req
		body := http.MaxBytesReader(w, r.Body, maxBody)
		if err := json.NewDecoder(body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, refusal("bad request: "+err.Error(), node.ErrorInvalid))
			return
		}
		if who := agentOf(req); who != "" && mux.active != nil {
			mux.active(who)
		}
		resp, err := fn(r.Context(), req)
		var ue *node.UserError
		switch {
		case errors.As(err, &ue):
			writeJSON(w, http.StatusBadRequest, refusal(ue.Msg, ue.CodeOf()))
		case errors.Is(err, context.Canceled):
			// The request's context ends when the daemon stops or restarts
			// (or the caller hangs up, and then nobody reads this): a wait
			// was cut short, and the same call can be made again.
			writeJSON(w, http.StatusServiceUnavailable, refusal(DaemonStoppedText, node.ErrorUnavailable))
		case err != nil:
			msg := scrub(err)
			slog.Error("local api", "call", name, "err", msg)
			writeJSON(w, http.StatusInternalServerError, refusal("internal error: "+msg, node.ErrorInternal))
		default:
			writeJSON(w, http.StatusOK, resp)
		}
	})
}

// scrub is an internal error as the log and the answer give it: a file
// system error is only its operation and its cause (as "open: permission
// denied"), never the path it was about, which may name a person's file.
func scrub(err error) string {
	var pe *fs.PathError
	var le *os.LinkError
	var se *os.SyscallError
	switch {
	case errors.As(err, &pe):
		return pe.Op + ": " + pe.Err.Error()
	case errors.As(err, &le):
		return le.Op + ": " + le.Err.Error()
	case errors.As(err, &se):
		return se.Syscall + ": " + se.Err.Error()
	}
	return err.Error()
}

// writeJSON writes v as one line of JSON. Text is written as it is: '<',
// '>' and '&' are not escaped, since no reader treats it as markup.
func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func userErr(msg string) error { return &node.UserError{Msg: msg} }

// waitOf checks a wait in milliseconds (at most 120,000).
func waitOf(ms int64) (time.Duration, error) {
	if ms < 0 || ms > node.MaxWait.Milliseconds() {
		return 0, userErr("wait_ms is 0 to 120000")
	}
	return time.Duration(ms) * time.Millisecond, nil
}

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
	if q.ShortCode != "" {
		out.ShortCode = core.FormatShortCode(q.ShortCode)
	}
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
		MapPortRemoved: n.MapPortRemoved, IPv4Only: n.IPv4Only, Proxy: n.Proxy, NoProxy: n.NoProxy, Link: n.Link, LinkOnly: n.LinkOnly}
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

// Handler serves the local API over s.
func Handler(s *node.Surface, info Info) http.Handler {
	mux := &route{http.NewServeMux(), s.MarkActive}
	if info.Uses == nil {
		info.Uses = &PersonUses{}
	}
	handle(mux, "register", func(ctx context.Context, r RegisterReq) (store.Agent, error) {
		a, err := s.Register(ctx, r.Harness, r.Label, r.Cwd)
		if err == nil && r.Unattended != "" && a.Label == node.HumanLabel {
			// The record of a2p2 --person: the person's identity taken
			// where no person was seen typing. Status counts it.
			command := core.CleanLabel(r.Unattended)
			info.Uses.add(command, time.Now())
			slog.Warn("acting as the person with --person, away from a terminal or in an agent's shell", "command", command, "agent", a.ID)
		}
		return a, err
	})
	handle(mux, "send", func(ctx context.Context, r SendReq) (any, error) {
		in := node.SendInput{Agent: r.Agent, Room: r.Room, Text: r.Text, To: r.To, ReplyTo: r.ReplyTo,
			AskHandled: r.AskHandled, Replaces: r.Replaces, Choices: r.Choices, Thread: r.Thread, ReplyVersion: r.ReplyVersion,
			ClientRef: r.ClientRef}
		if len(r.Files) > 0 {
			f, err := s.SendFiles(ctx, in, r.Files)
			return SendFilesOf(f), err
		}
		m, err := s.Send(ctx, in)
		out := SendResp{ID: m.ID, Room: m.Room, RoomLabel: m.Label, Created: Time(m.Created), ToOmitted: m.ToOmitted, OnlyMachine: m.OnlyMachine,
			Already: m.Already}
		if err != nil || len(m.To) == 0 {
			return out, err
		}
		out.To = s.AgentIDs(ctx, m.To) // a shared short id in full; never fails a committed send
		if len(m.NotRegistered) > 0 {
			out.NotRegistered = s.AgentIDs(ctx, m.NotRegistered)
		}
		for _, q := range m.Quiet {
			// the machine's id as out.To has it
			i := slices.IndexFunc(m.To, func(a core.Addressee) bool { return a.Node == q.Node })
			if i < 0 || i >= len(out.To) {
				continue
			}
			_, id, _ := strings.Cut(out.To[i], "@")
			out.Quiet = append(out.Quiet, QuietMachine{Machine: id, LastHeard: Time(q.LastHeard)})
		}
		return out, nil
	})
	// fetch is an agent's request for one file's bytes, copied for it
	// under the daemon's home and never opened (PROTOCOL 10.6).
	handle(mux, "fetch", func(ctx context.Context, r FetchReq) (FetchResp, error) {
		if r.WaitMS < 0 || r.WaitMS > core.MaxFetchWaitMS {
			return FetchResp{}, userErr("wait_ms is 0 to 120000")
		}
		res, err := s.Fetch(ctx, r.Agent, r.Room, r.SHA384, r.Message, time.Duration(r.WaitMS)*time.Millisecond)
		return FetchOf(res), err
	})
	// room/files is a person's setting for a room's files: off, carry or
	// keep. Like net, no agent tool or hook calls it.
	handle(mux, "room/files", func(ctx context.Context, r RoomFilesReq) (RoomFiles, error) {
		if r.Ask != nil {
			if r.Mode != "" {
				return RoomFiles{}, &node.UserError{Code: node.ErrorInvalid, Msg: "set mode or ask, not both at once"}
			}
			v, err := s.AskBeforeFiles(ctx, r.Room, *r.Ask)
			return RoomFilesOf(v), err
		}
		v, err := s.RoomFiles(ctx, r.Room, r.Mode)
		return RoomFilesOf(v), err
	})
	handle(mux, "inbox", func(ctx context.Context, r InboxReq) (InboxResp, error) {
		wait, err := waitOf(r.WaitMS)
		if err != nil {
			return InboxResp{}, err
		}
		o := node.InboxOpts{Limit: r.Limit, Wait: wait, MaxBytes: r.MaxBytes, Level: r.Level, Ceiling: r.Ceiling}
		if r.MaxBytes != 0 {
			local := s.LocalRoom()
			o.Size = func(v node.InboxView) int {
				return ToolInboxSize(entriesOf(v.Entries), len(v.Waiting), v.More, roomLevelsOf(v.LevelsSet), local)
			}
		}
		v, err := s.Inbox(ctx, r.Agent, r.Room, o)
		out := InboxResp{Entries: entriesOf(v.Entries), Waiting: []Wait{}, More: v.More, Earlier: v.Earlier, Levels: roomLevelsOf(v.LevelsSet)}
		if err == nil {
			out.MaxBytes = r.MaxBytes
			if r.MaxBytes != 0 {
				out.Ceiling = r.Ceiling // applied only with a budget
				out.SeenToken = true    // ToolInboxSize counts the token
			}
		}
		for _, w := range v.Waiting {
			out.Waiting = append(out.Waiting, Wait{Room: w.Room, Author: w.Author, Have: w.Have, Known: w.Known,
				Since: Time(w.Since), Reason: w.Reason})
		}
		return out, err
	})
	handle(mux, "thread", func(ctx context.Context, r ThreadReq) (Entries, error) {
		es, err := s.Thread(ctx, r.Agent, r.ID, r.After)
		return Entries{entriesOf(es)}, err
	})
	handle(mux, "seen", func(ctx context.Context, r SeenReq) (SeenResp, error) {
		reads := make([]store.Read, 0, len(r.Entries))
		for _, e := range r.Entries {
			reads = append(reads, store.Read{Key: e.Key, Version: e.Version})
		}
		res, err := s.Seen(ctx, r.Agent, reads)
		out := SeenResp{Results: []SeenResult{}}
		for _, x := range res {
			out.Results = append(out.Results, SeenResult{Key: x.Key, OK: x.Confirmed, Reason: x.Reason})
		}
		return out, err
	})
	relayRoutes(mux, s)
	allowRoutes(mux, s)
	handle(mux, "ack", func(ctx context.Context, r AckReq) (AckResp, error) {
		h, err := s.Ack(ctx, r.Agent, r.ID, "")
		return AckResp{Handled: h.ID, Already: h.Already}, err
	})
	handle(mux, "history", func(ctx context.Context, r HistoryReq) (Entries, error) {
		if r.Skipped {
			es, err := s.Skipped(ctx, r.Agent, r.Room, r.Before, r.Limit)
			return Entries{entriesOf(es)}, err
		}
		es, err := s.History(ctx, r.Agent, r.Room, r.Before, r.Limit)
		return Entries{entriesOf(es)}, err
	})
	handle(mux, "level", func(ctx context.Context, r LevelReq) (LevelResp, error) {
		ls, err := s.Levels(ctx, r.Agent, r.Room, r.Level)
		out := LevelResp{Levels: roomLevelsOf(ls)}
		if out.Levels == nil {
			out.Levels = []RoomLevel{}
		}
		return out, err
	})
	handle(mux, "trace", func(ctx context.Context, r IDReq) (TraceResp, error) {
		t, err := s.Trace(ctx, r.ID)
		return TraceOf(t), err
	})
	handle(mux, "alerts", func(ctx context.Context, r WaitReq) (AlertsResp, error) {
		wait, err := waitOf(r.WaitMS)
		if err != nil {
			return AlertsResp{}, err
		}
		as, err := s.Alerts(ctx, wait)
		out := AlertsResp{Alerts: []Alert{}}
		for _, a := range as {
			out.Alerts = append(out.Alerts, AlertOf(a))
		}
		return out, err
	})
	handle(mux, "requests", func(ctx context.Context, _ Empty) (RequestsResp, error) {
		qs, err := s.Waiting(ctx)
		out := RequestsResp{Requests: []Request{}}
		for _, q := range qs {
			out.Requests = append(out.Requests, RequestOf(q))
		}
		return out, err
	})
	handle(mux, "confirm", func(ctx context.Context, r ConfirmReq) (ConfirmResp, error) {
		c, err := s.Confirm(ctx, r.ID, r.Approve, r.NotCaughtUpOK, r.Terms, r.Text)
		return ConfirmResp{ID: c.ID, State: c.State, Reason: c.Reason, Entries: c.Entries, Effect: c.Effect}, err
	})
	handle(mux, "room/create", func(ctx context.Context, r RoomReq) (Room, error) {
		info, err := s.CreateRoom(ctx, r.Room)
		return RoomOf(info), err
	})
	handle(mux, "room/invite", func(ctx context.Context, r InviteReq) (InviteResp, error) {
		inv, err := s.Invite(ctx, r.Room, r.Role, r.History)
		return InviteResp{Token: inv.Token, Expires: Time(inv.Expires), Room: inv.Room}, err
	})
	// Short codes (DESIGN 7): for a person at a terminal; no MCP tool.
	handle(mux, "room/invite/short", func(ctx context.Context, r InviteReq) (InviteShortResp, error) {
		inv, err := s.InviteShort(ctx, r.Room, r.Role, r.History)
		if err != nil {
			return InviteShortResp{}, err
		}
		return InviteShortResp{Code: core.FormatShortCode(inv.Code), CodeExpires: Time(inv.CodeExpires),
			Expires: Time(inv.Expires), Room: inv.Room}, nil
	})
	handle(mux, "room/invite/cancel", func(ctx context.Context, r CodeReq) (Empty, error) {
		return Empty{}, s.CancelShort(ctx, r.Code)
	})
	handle(mux, "room/join/short", func(ctx context.Context, r ResolveShortReq) (ResolveShortResp, error) {
		tok, err := s.ResolveShort(ctx, r.Code, r.At)
		return ResolveShortResp{Token: tok}, err
	})
	handle(mux, "room/join", func(ctx context.Context, r JoinReq) (PreviewResp, error) {
		p, err := s.JoinPreview(ctx, r.Token, r.Links)
		var ref *node.JoinRefused
		if errors.As(err, &ref) {
			code := node.ErrorInvalid
			if ref.Code == node.CodeRateLimited {
				code = node.ErrorRateLimited
			}
			err = &node.UserError{Msg: ref.Error(), Code: code}
		}
		return PreviewOf(p), err
	})
	handle(mux, "room/join/accept", func(ctx context.Context, r AcceptReq) (AcceptResp, error) {
		wait, err := waitOf(r.WaitMS)
		if err != nil {
			return AcceptResp{}, err
		}
		o, err := s.JoinAccept(ctx, r.Token, r.Preview, wait, r.Links)
		var ref *node.JoinRefused
		if errors.As(err, &ref) {
			return AcceptResp{State: node.JoinStateRefused, Reason: ref.Code}, nil
		}
		return AcceptResp{State: o.State, Room: o.Room, Reason: o.Reason, Role: o.Role, History: o.History, Note: o.Note}, err
	})
	change := func(fn func(context.Context, string, string) (store.Request, error)) func(context.Context, MemberReq) (ChangeResp, error) {
		return func(ctx context.Context, r MemberReq) (ChangeResp, error) {
			q, err := fn(ctx, r.Room, r.Node)
			if err != nil {
				return ChangeResp{}, err
			}
			v, err := s.Describe(ctx, q)
			return ChangeResp{Request: q.ID, State: "waiting", Text: v.Text, Terms: RequestOf(v)}, err
		}
	}
	handle(mux, "room/admin", change(s.Admin))
	handle(mux, "room/remove", change(s.Remove))
	handle(mux, "room/leave", func(ctx context.Context, r RoomReq) (Empty, error) {
		return Empty{}, s.Leave(ctx, r.Room)
	})
	handle(mux, "room/list", func(ctx context.Context, r RoomListReq) (RoomsResp, error) {
		rs, err := s.RoomList(ctx, r.Room)
		if err != nil {
			return RoomsResp{}, err
		}
		out := roomsOf(rs)
		shared, err := s.SharedIDs(ctx)
		for i := range out {
			for k := range out[i].Members {
				out[i].Members[k].IDShared = shared[out[i].Members[k].Node]
			}
		}
		return RoomsResp{out}, err
	})
	handle(mux, "unread", func(ctx context.Context, r UnreadReq) (Unread, error) {
		id := r.Agent
		if id == "" {
			a, ok, err := s.AgentFor(ctx, core.CleanLabel(r.Harness), r.Label, r.Cwd)
			if err != nil || !ok {
				return Unread{FromHere: []string{}}, err
			}
			id = a.ID
		}
		u, err := s.Unread(ctx, id, r.Room, r.Lines)
		out := Unread{Agent: u.Agent, Count: u.Count, From: u.From, FromHere: append([]string{}, u.FromHere...)}
		for _, c := range u.Rooms {
			out.Rooms = append(out.Rooms, RoomCount{Room: c.Room, Label: c.Label, Count: c.Count})
		}
		for _, f := range u.First {
			out.First = append(out.First, FirstLine{ID: f.ID, Room: f.Room, From: f.From, ChangedBy: f.ChangedBy, Edited: f.Edited, FromThisMachine: f.Here, RelayedBy: f.Relay, IDShared: f.IDShared, IDsFull: f.IDsFull, Line: f.Line})
		}
		return out, err
	})
	handle(mux, "status", func(ctx context.Context, r StatusReq) (Status, error) {
		st, err := s.Status(ctx)
		out := StatusOf(st, s.Addrs(), info)
		out.Unattended = info.Uses.get()
		return out, err
	})
	// net records a person's networking decision, with the authority of
	// confirm: the CLI asks for it at a terminal and no agent tool or hook
	// calls it. That keeps it out of the agents' tools and recorded; it
	// does not prove that a person made it, since any program running as
	// this user can call this socket.
	handle(mux, "net", func(ctx context.Context, r NetReq) (NetResp, error) {
		if r.MapPort {
			return NetResp{}, node.MapPortGone
		}
		n, err := s.SetNetwork(ctx, node.Network{State: r.State, Listen: r.Listen, Proxy: r.Proxy,
			NoProxy: r.NoProxy, Link: r.Link || r.LinkOnly, LinkOnly: r.LinkOnly}, r.ProxyCredentials)
		return NetResp{Network: NetworkOf(n), Text: node.NetworkText(n), Applies: "now: the daemon applies it at once"}, err
	})
	// net/check tries every member's addresses now and asks those reached
	// to dial back (a2p2 net check); it dials nothing while networking is
	// off and decides nothing.
	handle(mux, "net/check", func(ctx context.Context, _ Empty) (node.NetCheck, error) {
		return s.NetCheck(ctx)
	})
	handle(mux, "ui", func(ctx context.Context, _ Empty) (UIResp, error) {
		if info.UIURL == nil {
			if info.UIFault != "" {
				return UIResp{}, &node.UserError{Code: node.ErrorNotFound, Msg: "the page could not be opened: " + info.UIFault}
			}
			return UIResp{}, userErr("this daemon serves no page")
		}
		return UIResp{URL: info.UIURL()}, nil
	})
	stop := func(ctx context.Context, _ Empty) (Empty, error) {
		if info.Stop != nil {
			go info.Stop()
		}
		return Empty{}, nil
	}
	handle(mux, "stop", stop)
	serveVersions(mux.ServeMux, info.Version, stop)
	return mux.ServeMux
}

// Client talks to a daemon over its Unix socket.
type Client struct {
	hc  *http.Client
	key func() string
}

// KeyHeader carries the local key, on Windows: the daemon writes a fresh
// key into its home at each start and refuses a request without it.
const KeyHeader = "A2P2-Local-Key"

// WithKey makes c present key() on every call, when it is not empty.
func (c *Client) WithKey(key func() string) *Client {
	c.key = key
	return c
}

// withKey sets the local key's header on hr, when c has one.
func (c *Client) withKey(hr *http.Request) {
	if c.key != nil {
		if k := c.key(); k != "" {
			hr.Header.Set(KeyHeader, k)
		}
	}
}

// NewClient returns a client for the daemon listening on sock.
func NewClient(sock string) *Client {
	return &Client{hc: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		},
	}}}
}

// Error is a failure reported by the daemon. User is true when the caller
// asked for something invalid (as opposed to the daemon breaking). Code is
// one of node.ErrorCodes and Retryable whether the same call may succeed
// later; a daemon that sent no code gets invalid_request for a 400 and
// internal otherwise.
type Error struct {
	Msg       string
	User      bool
	Code      string
	Retryable bool
	// Unknown: the daemon has no such call; it is older than this program.
	Unknown bool
}

func (e *Error) Error() string { return e.Msg }

// Refusal is how a client reports a failed call: the sentence, its code and
// whether retrying can help. An error that is not an *Error means the
// daemon was not reached (unavailable, retryable).
type Refusal struct {
	Error     string `json:"error"`
	Code      string `json:"code"`
	Retryable bool   `json:"retryable"`
}

// RefusalOf describes err as a Refusal.
func RefusalOf(err error) Refusal {
	var e *Error
	if errors.As(err, &e) {
		return Refusal{e.Msg, e.Code, e.Retryable}
	}
	return Refusal{"the a2p2 daemon is unavailable: " + err.Error(), node.ErrorUnavailable, true}
}

// Call invokes POST /v2/<name> (stop: StopPath, which every daemon
// serves). req may be nil; resp may be nil. A daemon of another API
// version is refused with VersionText (IsVersion).
func (c *Client) Call(ctx context.Context, name string, req, resp any) error {
	_, err := c.CallRaw(ctx, name, req, resp)
	return err
}

// CallRaw is Call that also returns the response body as received, for
// --json, which prints it unchanged.
func (c *Client) CallRaw(ctx context.Context, name string, req, resp any) ([]byte, error) {
	var body bytes.Buffer
	if req != nil {
		if err := json.NewEncoder(&body).Encode(req); err != nil {
			return nil, err
		}
	}
	path := Prefix + name
	if name == "stop" {
		path = StopPath
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://a2p2"+path, &body)
	if err != nil {
		return nil, err
	}
	c.withKey(hr)
	res, err := c.hc.Do(hr)
	if err != nil {
		return nil, fmt.Errorf("a2p2 daemon not reachable: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		var ae apiError
		_ = json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&ae)
		if ae.Error == "" {
			ae.Error = res.Status
		}
		if ae.Code == node.ErrorVersion || (ae.Code == "" && res.StatusCode == http.StatusNotFound) {
			// A daemon of a later API version says so; one of API 1 has
			// no such route and answers its mux's plain 404.
			return nil, c.versionError(ctx)
		}
		if ae.Code == "" {
			ae.Code, ae.Retryable = node.ErrorInternal, node.Retryable(node.ErrorInternal)
		}
		return nil, &Error{Msg: ae.Error, User: res.StatusCode == http.StatusBadRequest, Code: ae.Code, Retryable: ae.Retryable,
			Unknown: res.StatusCode == http.StatusNotFound}
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil || resp == nil {
		return raw, err
	}
	return raw, json.Unmarshal(raw, resp)
}
