package wire

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

const PullVersion = 3

const (
	MaxPullAuthors   = 1024
	MaxDetailAuthors = 16
	MaxLogHeads      = 64
	MaxLogExtra      = 256
	MaxLogEntries    = 256
	MaxPageRecords   = 512
	MaxOfferRecords  = 512
	MaxAddrs         = 8
	MaxAddrBytes     = 255
	MaxWaitMS        = 60000
	MaxRequestBytes  = 4 << 20
	MaxResponseBytes = 8 << 20
	MaxPeersListed   = 64
	maxErrorDetail   = 200
	digestDomain     = "a2p2 digest v3"
	sumDomain        = "a2p2 sum v3"
)

// StreamDetail says what a machine holds of one epoch of one author.
type StreamDetail struct {
	E  string  `json:"e"`
	C  int64   `json:"c"`
	X  int64   `json:"x"`
	NB []int64 `json:"nb,omitempty"`
	W  []int64 `json:"w,omitempty"`
}

type PullRequest struct {
	V         int                       `json:"v"`
	Room      string                    `json:"room"`
	Sum       string                    `json:"sum,omitempty"`
	Seen      string                    `json:"seen,omitempty"`
	Snap      string                    `json:"snap,omitempty"`
	Detail    map[string][]StreamDetail `json:"detail,omitempty"`
	Log       PullLog                   `json:"log"`
	Offer     []json.RawMessage         `json:"offer,omitempty"`
	OfferMore bool                      `json:"offer_more,omitempty"`
	Addrs     []string                  `json:"addrs,omitempty"`
	WaitMS    int64                     `json:"wait_ms,omitempty"`
	Push      bool                      `json:"push,omitempty"`

	Peers bool `json:"peers,omitempty"`

	// Date is the peer's clock, by the header of that name; zero without one.
	Date time.Time `json:"-"`
}

type PullLog struct {
	Heads   []string          `json:"heads,omitempty"`
	Extra   []string          `json:"extra,omitempty"`
	Entries []json.RawMessage `json:"entries,omitempty"`
	More    bool              `json:"more,omitempty"`
}

type PullResponse struct {
	V       int                       `json:"v"`
	Same    bool                      `json:"same,omitempty"`
	Authors []string                  `json:"authors,omitempty"`
	Digests map[string]string         `json:"digests,omitempty"`
	Sum     string                    `json:"sum,omitempty"`
	Detail  map[string][]StreamDetail `json:"detail,omitempty"`
	Log     PullLog                   `json:"log"`
	Page    []json.RawMessage         `json:"page,omitempty"`
	More    bool                      `json:"more,omitempty"`
	Peers   []PullPeer                `json:"peers,omitempty"`

	Want []PullWant `json:"want,omitempty"`

	// Parsed is the receiver's own memo of Page, parsed once. It never travels.
	Parsed any `json:"-"`

	// Date is the peer's clock, by the header of that name; zero without one.
	Date time.Time `json:"-"`
}

type PullPeer struct {
	Node  string   `json:"node"`
	Addrs []string `json:"addrs,omitempty"`
	Seen  string   `json:"seen,omitempty"`
}

type PullError struct {
	Status int    `json:"-"`
	Code   string `json:"error"`
	Detail string `json:"detail,omitempty"`

	RetryAfter time.Duration `json:"-"`
}

func (e *PullError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("pull refused: %d %s: %s", e.Status, e.Code, e.Detail)
	}
	return fmt.Sprintf("pull refused: %d %s", e.Status, e.Code)
}

const (
	CodeBadRequest  = "bad_request"
	CodeNotMember   = "not_member"
	CodeTooLarge    = "too_large"
	CodeUnavailable = "unavailable"
	CodeRateLimited = "rate_limited"
)

// PullTransport carries one pull to a member and its answer back.
type PullTransport interface {
	Pull(ctx context.Context, peer string, req *PullRequest) (*PullResponse, error)
}

func Refuse(status int, code, detail string) *PullError {
	if len(detail) > maxErrorDetail {
		detail = detail[:maxErrorDetail]
	}
	return &PullError{Status: status, Code: code, Detail: detail}
}

func BadRequest(format string, a ...any) *PullError {
	return Refuse(400, CodeBadRequest, fmt.Sprintf(format, a...))
}

func NotMember() *PullError { return Refuse(403, CodeNotMember, "") }

func Digest(d []StreamDetail) string {
	h := sha512.New384()
	h.Write([]byte(digestDomain))
	h.Write([]byte{0})
	for _, s := range d {
		fmt.Fprintf(h, "%s:%d:%d:%s:%s\n", s.E, s.C, s.X, joinInts(s.NB), joinInts(s.W))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func Sum(digests map[string]string) string {
	h := sha512.New384()
	h.Write([]byte(sumDomain))
	h.Write([]byte{0})
	for _, a := range slices.Sorted(maps.Keys(digests)) {
		fmt.Fprintf(h, "%s:%s\n", a, digests[a])
	}
	return hex.EncodeToString(h.Sum(nil))
}

func joinInts(xs []int64) string {
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = strconv.FormatInt(x, 10)
	}
	return strings.Join(parts, ",")
}

func CheckDetail(d []StreamDetail) error {
	prev := ""
	for _, s := range d {
		if !validEpoch(s.E) || s.E <= prev {
			return fmt.Errorf("detail epochs")
		}
		prev = s.E
		if s.C < 1 || s.C > 1<<53-1 {
			return fmt.Errorf("detail position")
		}
		if s.X < 0 || s.X > s.C {
			return fmt.Errorf("detail floor")
		}
		last := s.X
		for _, n := range s.NB {
			if n <= last || n > s.C {
				return fmt.Errorf("detail nb")
			}
			last = n
		}
		for i := 1; i < len(s.W); i++ {
			if s.W[i] <= s.W[i-1] {
				return fmt.Errorf("detail w order")
			}
		}

		j := 0
		for _, n := range s.W {
			for j < len(s.NB) && s.NB[j] < n {
				j++
			}
			if j == len(s.NB) || s.NB[j] != n {
				return fmt.Errorf("detail w")
			}
		}
	}
	return nil
}

func validEpoch(e string) bool {
	if len(e) != 16 || e == "0000000000000000" {
		return false
	}
	for _, c := range e {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func UniqueIDs(xs []string) bool {
	seen := map[string]bool{}
	for _, x := range xs {
		if len(x) != core.IDHexLen || !core.IsLowerHex(x) || seen[x] {
			return false
		}
		seen[x] = true
	}
	return true
}

func (q *PullRequest) Validate() *PullError {
	switch {
	case q.V != PullVersion:
		return BadRequest("v")
	case !core.IsRoomID(q.Room):
		return BadRequest("room")
	case (q.Sum == "") == (q.Snap == ""):
		return BadRequest("exactly one of sum or snap")
	case !ValidHash(q.Sum) || !ValidHash(q.Snap) || !ValidHash(q.Seen):
		return BadRequest("sum, seen or snap")
	case q.Seen != "" && q.Sum == "":
		return BadRequest("seen goes with sum")
	case (q.Snap == "") != (q.Detail == nil):
		return BadRequest("snap and detail go together")
	case len(q.Detail) > MaxDetailAuthors:
		return BadRequest("detail")
	case len(q.Log.Heads) < 1 || len(q.Log.Heads) > MaxLogHeads || !UniqueIDs(q.Log.Heads):
		return BadRequest("log heads")
	case len(q.Log.Extra) > MaxLogExtra || !UniqueIDs(q.Log.Extra):
		return BadRequest("log extra")
	case len(q.Log.Entries) > MaxLogEntries:
		return BadRequest("log entries")
	case q.Log.More:
		return BadRequest("log more")
	case len(q.Offer) > MaxOfferRecords:
		return BadRequest("offer")
	case q.OfferMore && len(q.Offer) == 0:
		return BadRequest("offer_more")
	case len(q.Addrs) > MaxAddrs:
		return BadRequest("addrs")
	case q.WaitMS < 0 || q.WaitMS > MaxWaitMS:
		return BadRequest("wait_ms")
	case q.Push && q.WaitMS == 0:
		return BadRequest("push goes with wait_ms")
	case q.Sum == "" && (q.WaitMS != 0 || q.Peers):
		return BadRequest("wait_ms and peers go with sum")
	}
	for a, d := range q.Detail {
		if !core.ValidNode(a) || d == nil || CheckDetail(d) != nil {
			return BadRequest("detail")
		}
	}
	for _, a := range q.Addrs {
		if a == "" || len(a) > MaxAddrBytes {
			return BadRequest("addr")
		}
	}
	return nil
}

func ValidHash(s string) bool { return s == "" || len(s) == core.HashHexLen && core.IsLowerHex(s) }

type PullWant struct {
	M string `json:"m"`
	V string `json:"v"`
	H string `json:"h"`
}

// Pushed says that an answer to an opening is a push. An answer to a continuing request has no sum.
func (r *PullResponse) Pushed() bool { return r.Sum != "" && len(r.Page) > 0 && r.Authors == nil }

func (r *PullResponse) GoodPush() bool {
	return ValidHash(r.Sum) && !r.Same && !r.More && r.Digests == nil && r.Detail == nil &&
		len(r.Log.Entries) == 0 && !r.Log.More
}
