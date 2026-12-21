package node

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

func previewID(p Preview) string {
	h := sha512.New384()
	for _, l := range []string{"a2p2 join preview 3", p.Room, p.Label, p.Create, p.Role,
		strconv.FormatBool(p.History), strconv.FormatBool(p.Member), p.Admin, joinTime(p.Expires)} {
		h.Write([]byte(l + "\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

type JoinReply struct {
	Status     int
	Body       []byte
	RetryAfter time.Duration
}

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
	case q.Proof != "" && !core.IsLowerHex(q.Proof) || q.Proof != "" && len(q.Proof) != 2*core.JoinProofBytes:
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
