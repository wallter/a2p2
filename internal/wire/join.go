package wire

import (
	"context"
	"encoding/json"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// The join protocol: its version, limits, operations, states and refusal codes.
const JoinVersion = 3

const (
	OpensPerMinute     = 10
	MaxJoinEntries     = 256
	MaxJoinRequestSize = 16 << 10
)

const (
	JoinOpen   = "open"
	JoinAccept = "accept"
	JoinPoll   = "poll"

	JoinStatePreviewed = "previewed"
	JoinStateAccepted  = "accepted"
	JoinStateSigned    = "signed"
	JoinStateRefused   = "refused"
	JoinStateExpired   = "expired"
	JoinStateRemoved   = "removed"

	CodeBadSecret = "bad_secret"
	CodeDeclined  = "declined"
	CodeRevoked   = "revoked"
	CodeExpired   = "expired"
	CodeRemoved   = "removed"
	CodeWrongKey  = "wrong_key"
)

const (
	JoinStatusOK                 = 200
	JoinStatusAccepted           = 202
	JoinStatusBadRequest         = 400
	JoinStatusForbidden          = 403
	JoinStatusTooManyRequests    = 429
	JoinStatusServiceUnavailable = 503
)

type JoinRequest struct {
	V      int      `json:"v"`
	Op     string   `json:"op"`
	Invite string   `json:"invite,omitempty"`
	Proof  string   `json:"proof,omitempty"`
	Name   string   `json:"name,omitempty"`
	Addrs  []string `json:"addrs,omitempty"`
	After  int64    `json:"after,omitempty"`

	Terms string `json:"terms,omitempty"`
}

var joinRequestFields = []string{"v", "op", "invite", "proof", "name", "addrs", "after", "terms"}

type JoinRoom struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Create string `json:"create"`
}

type JoinAnswer struct {
	State   string    `json:"state,omitempty"`
	Room    *JoinRoom `json:"room,omitempty"`
	Role    string    `json:"role,omitempty"`
	History bool      `json:"history,omitempty"`

	Member bool   `json:"member,omitempty"`
	Admin  string `json:"admin,omitempty"`

	AdminName string            `json:"admin_name,omitempty"`
	Expires   string            `json:"expires,omitempty"`
	RetryMS   int64             `json:"retry_ms,omitempty"`
	Entries   []json.RawMessage `json:"entries,omitempty"`
	More      bool              `json:"more,omitempty"`

	Next  int64    `json:"next,omitempty"`
	Heads []string `json:"heads,omitempty"`
	Error string   `json:"error,omitempty"`
}

var joinAnswerFields = []string{"state", "room", "role", "history", "member", "admin", "admin_name", "expires", "retry_ms", "entries",
	"more", "next", "heads", "error"}

type JoinReply struct {
	Status     int
	Body       []byte
	RetryAfter time.Duration
}

type JoinTransport interface {
	Join(ctx context.Context, addrs []string, check func(server string) error, body []byte) (JoinReply, error)
}

// DecodeJoinAnswer reads an answer strictly. a is filled as far as it could be read.
func DecodeJoinAnswer(body []byte, a *JoinAnswer) bool {
	return core.CheckStrictObject(body, joinAnswerFields...) == nil && json.Unmarshal(body, a) == nil
}

func NewJoinReply(status int, a JoinAnswer) JoinReply {
	b, _ := json.Marshal(a)
	return JoinReply{Status: status, Body: b}
}

func JoinRefusal(code string) JoinReply {
	return NewJoinReply(JoinStatusForbidden, JoinAnswer{Error: code})
}

func BadJoin(detail string) JoinReply {
	return NewJoinReply(JoinStatusBadRequest, JoinAnswer{Error: CodeBadRequest + ": " + detail})
}

func DecodeJoinRequest(body []byte) (JoinRequest, string) {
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
	case !ValidHash(q.Invite) || q.Invite == "":
		return q, "invite"
	case q.Op != JoinPoll && (q.Proof == "" || q.After != 0):
		return q, "open and accept carry the proof and no after"
	case q.Op == JoinPoll && q.Proof != "":
		return q, "poll carries no proof"
	case q.Proof != "" && !core.IsLowerHex(q.Proof) || q.Proof != "" && len(q.Proof) != 2*core.JoinProofBytes:
		return q, "proof"
	case (q.Op == JoinAccept) != (q.Terms != ""), !ValidHash(q.Terms):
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
