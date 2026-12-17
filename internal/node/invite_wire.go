package node

// The join exchange on the wire: the request, the answer, the reply
// and what decodes them (PROTOCOL section 5).

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

const (
	joinStatusOK                 = 200
	joinStatusAccepted           = 202
	joinStatusBadRequest         = 400
	joinStatusForbidden          = 403
	joinStatusTooManyRequests    = 429
	joinStatusServiceUnavailable = 503
)

// ---- the wire ----

// JoinRequest is the body of POST /p/v3/join (PROTOCOL 5.2). Every
// request names the invite by its id, the hex SHA-384 of the secret; open
// and accept also carry Proof, core.JoinProof of the secret, this
// machine's node id and the admin's, in hex. The secret itself is never
// sent.
type JoinRequest struct {
	V      int      `json:"v"`
	Op     string   `json:"op"`
	Invite string   `json:"invite,omitempty"`
	Proof  string   `json:"proof,omitempty"`
	Name   string   `json:"name,omitempty"`
	Addrs  []string `json:"addrs,omitempty"`
	After  int64    `json:"after,omitempty"`
	// Terms, on accept only: the identifier of the preview the person
	// approved (previewID).
	Terms string `json:"terms,omitempty"`
}

var joinRequestFields = []string{"v", "op", "invite", "proof", "name", "addrs", "after", "terms"}

// JoinRoom is the room as a preview and a signed answer name it.
type JoinRoom struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Create string `json:"create"`
}

// JoinAnswer is every answer of PROTOCOL 5.3; fields whose value
// would be zero or false are omitted (section 0).
type JoinAnswer struct {
	State   string    `json:"state,omitempty"`
	Room    *JoinRoom `json:"room,omitempty"`
	Role    string    `json:"role,omitempty"`
	History bool      `json:"history,omitempty"`
	// Member (a reading of 5.3): the joiner is a member already; role and
	// history are what it has, and approval returns the log and changes
	// nothing.
	Member bool   `json:"member,omitempty"`
	Admin  string `json:"admin,omitempty"`
	// AdminName, in a preview: the admin machine's name, display only
	// (a label, core.ValidLabel); the joiner records it for status.
	AdminName string            `json:"admin_name,omitempty"`
	Expires   string            `json:"expires,omitempty"`
	RetryMS   int64             `json:"retry_ms,omitempty"`
	Entries   []json.RawMessage `json:"entries,omitempty"`
	More      bool              `json:"more,omitempty"`
	// Next is the position of the page's last entry, which the joiner
	// sends back as after; Heads, on the last page only, are the server's
	// accepted heads, which the joiner must end up accepting.
	Next  int64    `json:"next,omitempty"`
	Heads []string `json:"heads,omitempty"`
	Error string   `json:"error,omitempty"`
}

var joinAnswerFields = []string{"state", "room", "role", "history", "member", "admin", "admin_name", "expires", "retry_ms", "entries",
	"more", "next", "heads", "error"}

// previewID identifies everything a preview showed: the hex SHA-384 of
// the lines below, each ending in a newline. A person approves exactly
// this, and accept carries it.
func previewID(p Preview) string {
	h := sha512.New384()
	for _, l := range []string{"a2p2 join preview 3", p.Room, p.Label, p.Create, p.Role,
		strconv.FormatBool(p.History), strconv.FormatBool(p.Member), p.Admin, joinTime(p.Expires)} {
		h.Write([]byte(l + "\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// JoinReply is an answer as the transport carries it.
type JoinReply struct {
	Status     int
	Body       []byte
	RetryAfter time.Duration // with 429 and 503
}

// JoinTransport carries one join request to the admin machine at one of
// addrs, in order, until one answers. Before any byte of body is sent it
// calls check with the node id of the key the server proved it holds; if
// check fails it sends nothing, tries no other address and returns check's
// error. The server is given the caller's authenticated node id.
type JoinTransport interface {
	Join(ctx context.Context, addrs []string, check func(server string) error, body []byte) (JoinReply, error)
}

const timeLayout = "2006-01-02T15:04:05.000Z"

func joinTime(t time.Time) string { return t.UTC().Format(timeLayout) }

func joinReply(status int, a JoinAnswer) JoinReply {
	b, _ := json.Marshal(a)
	return JoinReply{Status: status, Body: b}
}

func joinRefusal(code string) JoinReply {
	return joinReply(joinStatusForbidden, JoinAnswer{Error: code})
}

func badJoin(detail string) JoinReply {
	return joinReply(joinStatusBadRequest, JoinAnswer{Error: CodeBadRequest + ": " + detail})
}

// decodeJoinRequest checks a request body: strict JSON (PROTOCOL
// section 0), then the fields each operation takes.
func decodeJoinRequest(body []byte) (JoinRequest, string) {
	var q JoinRequest
	if len(body) > MaxJoinRequestSize {
		return q, "too large"
	}
	if core.CheckStrictObject(body, joinRequestFields...) != nil || json.Unmarshal(body, &q) != nil {
		return q, "not strict json"
	}
	switch {
	case q.V != JoinVersion:
		return q, "v"
	case q.Op != JoinOpen && q.Op != JoinAccept && q.Op != JoinPoll:
		return q, "op"
	case !hash(q.Invite) || q.Invite == "":
		return q, "invite"
	case q.Op != JoinPoll && (q.Proof == "" || q.After != 0):
		return q, "open and accept carry the proof and no after"
	case q.Op == JoinPoll && q.Proof != "":
		return q, "poll carries no proof"
	case q.Proof != "" && !isLowerHex(q.Proof) || q.Proof != "" && len(q.Proof) != 2*core.JoinProofBytes:
		return q, "proof"
	case (q.Op == JoinAccept) != (q.Terms != ""), !hash(q.Terms):
		return q, "accept, and only accept, carries terms"
	case q.Op != JoinPoll && !core.ValidLabel(q.Name), q.Name != "" && !core.ValidLabel(q.Name):
		return q, "name"
	case len(q.Addrs) > core.TokenMaxAddrs:
		return q, "addrs"
	case q.After < 0:
		return q, "after"
	}
	for _, a := range q.Addrs {
		if !core.ValidAddr(a) {
			return q, "addr"
		}
	}
	return q, ""
}
