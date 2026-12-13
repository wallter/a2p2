package localapi

// The register, send and file-transfer calls: who acts here, a message
// sent with or without files, and the files a message holds.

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
		Request string   `json:"request"`
		State   string   `json:"state"`
		Message string   `json:"message,omitempty"`
		To      []string `json:"to,omitempty"` // the addressees as resolved; absent for everyone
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
		ID string `json:"id"`
		// Message is the message's id: for a replace or withdraw the id
		// the message keeps, which readers see and later commands name;
		// for a new message, the same as id.
		Message   string   `json:"message"`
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
)
