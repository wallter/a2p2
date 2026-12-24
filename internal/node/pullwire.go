package node

import (
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

const PullVersion = 3

const (
	MaxPullAuthors    = 1024
	MaxDetailAuthors  = 16
	MaxLogHeads       = 64
	MaxLogExtra       = 256
	MaxLogEntries     = 256
	MaxPageRecords    = 512
	MaxOfferRecords   = 512
	MaxAddrs          = 8
	MaxAddrBytes      = 255
	MaxWaitMS         = 60000
	MaxRequestBytes   = 4 << 20
	MaxResponseBytes  = 8 << 20
	MaxPeersListed    = 64
	maxErrorDetail    = 200
	digestDomain      = "a2p2 digest v3"
	sumDomain         = "a2p2 sum v3"
	pullRoundsPerPull = 32
)

var (
	maxRequestBytes = MaxRequestBytes
	maxLogExtra     = MaxLogExtra
)

type PullRequest struct {
	V         int                             `json:"v"`
	Room      string                          `json:"room"`
	Sum       string                          `json:"sum,omitempty"`
	Seen      string                          `json:"seen,omitempty"`
	Snap      string                          `json:"snap,omitempty"`
	Detail    map[string][]store.StreamDetail `json:"detail,omitempty"`
	Log       PullLog                         `json:"log"`
	Offer     []json.RawMessage               `json:"offer,omitempty"`
	OfferMore bool                            `json:"offer_more,omitempty"`
	Addrs     []string                        `json:"addrs,omitempty"`
	WaitMS    int64                           `json:"wait_ms,omitempty"`
	Push      bool                            `json:"push,omitempty"`

	Peers bool `json:"peers,omitempty"`
}

type PullLog struct {
	Heads   []string          `json:"heads,omitempty"`
	Extra   []string          `json:"extra,omitempty"`
	Entries []json.RawMessage `json:"entries,omitempty"`
	More    bool              `json:"more,omitempty"`
}

type PullResponse struct {
	V       int                             `json:"v"`
	Same    bool                            `json:"same,omitempty"`
	Authors []string                        `json:"authors,omitempty"`
	Digests map[string]string               `json:"digests,omitempty"`
	Sum     string                          `json:"sum,omitempty"`
	Detail  map[string][]store.StreamDetail `json:"detail,omitempty"`
	Log     PullLog                         `json:"log"`
	Page    []json.RawMessage               `json:"page,omitempty"`
	More    bool                            `json:"more,omitempty"`
	Peers   []PullPeer                      `json:"peers,omitempty"`

	Want []PullWant `json:"want,omitempty"`

	page []checkedRecord // see records
}

// records is Page, parsed at the first call.
func (r *PullResponse) records() []checkedRecord {
	if r.page == nil {
		r.page = parseRecords(r.Page)
	}
	return r.page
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
)

func pullErr(status int, code, detail string) *PullError {
	if len(detail) > maxErrorDetail {
		detail = detail[:maxErrorDetail]
	}
	return &PullError{Status: status, Code: code, Detail: detail}
}

func badRequest(format string, a ...any) *PullError {
	return pullErr(400, CodeBadRequest, fmt.Sprintf(format, a...))
}

func notMember() *PullError { return pullErr(403, CodeNotMember, "") }

func digestOf(d []store.StreamDetail) string {
	h := sha512.New384()
	h.Write([]byte(digestDomain))
	h.Write([]byte{0})
	for _, s := range d {
		fmt.Fprintf(h, "%s:%d:%d:%s:%s\n", s.E, s.C, s.X, joinInts(s.NB), joinInts(s.W))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func sumOf(digests map[string]string) string {
	h := sha512.New384()
	h.Write([]byte(sumDomain))
	h.Write([]byte{0})
	for _, a := range sortedIDs(digests) {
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

func differingAuthors(own summary, resp *PullResponse) []string {
	var out []string
	for _, a := range resp.Authors {
		if own.digests[a] != resp.Digests[a] {
			if _, ok := slices.BinarySearch(own.authors, a); ok {
				out = append(out, a)
			}
		}
	}
	slices.Sort(out)
	return out
}

func checkDetail(d []store.StreamDetail) error {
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

func uniqueIDs(xs []string) bool {
	seen := map[string]bool{}
	for _, x := range xs {
		if len(x) != core.IDHexLen || !core.IsLowerHex(x) || seen[x] {
			return false
		}
		seen[x] = true
	}
	return true
}

func (q *PullRequest) validate() *PullError {
	switch {
	case q.V != PullVersion:
		return badRequest("v")
	case !core.IsRoomID(q.Room):
		return badRequest("room")
	case (q.Sum == "") == (q.Snap == ""):
		return badRequest("exactly one of sum or snap")
	case !hash(q.Sum) || !hash(q.Snap) || !hash(q.Seen):
		return badRequest("sum, seen or snap")
	case q.Seen != "" && q.Sum == "":
		return badRequest("seen goes with sum")
	case (q.Snap == "") != (q.Detail == nil):
		return badRequest("snap and detail go together")
	case len(q.Detail) > MaxDetailAuthors:
		return badRequest("detail")
	case len(q.Log.Heads) < 1 || len(q.Log.Heads) > MaxLogHeads || !uniqueIDs(q.Log.Heads):
		return badRequest("log heads")
	case len(q.Log.Extra) > MaxLogExtra || !uniqueIDs(q.Log.Extra):
		return badRequest("log extra")
	case len(q.Log.Entries) > MaxLogEntries:
		return badRequest("log entries")
	case q.Log.More:
		return badRequest("log more")
	case len(q.Offer) > MaxOfferRecords:
		return badRequest("offer")
	case q.OfferMore && len(q.Offer) == 0:
		return badRequest("offer_more")
	case len(q.Addrs) > MaxAddrs:
		return badRequest("addrs")
	case q.WaitMS < 0 || q.WaitMS > MaxWaitMS:
		return badRequest("wait_ms")
	case q.Push && q.WaitMS == 0:
		return badRequest("push goes with wait_ms")
	case q.Sum == "" && (q.WaitMS != 0 || q.Peers):
		return badRequest("wait_ms and peers go with sum")
	}
	for a, d := range q.Detail {
		if !core.ValidNode(a) || d == nil || checkDetail(d) != nil {
			return badRequest("detail")
		}
	}
	for _, a := range q.Addrs {
		if a == "" || len(a) > MaxAddrBytes {
			return badRequest("addr")
		}
	}
	return nil
}

func hash(s string) bool { return s == "" || len(s) == core.HashHexLen && core.IsLowerHex(s) }
