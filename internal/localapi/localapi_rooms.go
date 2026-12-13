package localapi

// Rooms: creating them, inviting, joining, changing members and listing
// them.

// Requests and responses. Every call is POST /v2/<name> (Prefix).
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
		// Links: the person was shown the invite's link URLs and typed
		// yes to their use (a2p2 join asks); without it they are left out
		// of the join (D81).
		Links bool `json:"links,omitempty"`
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
)
