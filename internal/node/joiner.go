package node

// The joiner's side of the join exchange (DESIGN section 7,
// PROTOCOL 5): preview an invite, accept it once a person here has
// confirmed the preview, poll until the admin's person decides, then pin
// the room by the create entry id the preview showed and apply the room's
// log through Receive. Before the accept is sent the approved preview is
// recorded durably (the terms, the admin's full key, the room's local
// generation), so a restart resumes polling and an invite is used once;
// the secret is kept only in memory, between the preview and the accept,
// and never sent: open and accept carry a proof made with it (D78).
//
// This file holds the Joiner, its types and the join's vocabulary; the
// wire calls, the preview, the accept, the follow and the paging are in
// the joiner_*.go files, named for the phase they serve.

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// ErrWrongKey: the machine at the invite's address is not the admin the
// token names. Nothing was sent to it.
var ErrWrongKey = &UserError{Msg: CodeWrongKey + ": the machine at the invite's address is not the admin the invite names; nothing was sent"}

// Errors of the joiner that a person is shown.
var (
	ErrInviteUsed     = &UserError{"this invite was used on this machine already; ask for a new one", ErrorAlreadyDone}
	ErrNoPreview      = &UserError{Msg: "preview the invite first"}
	ErrRoomChanged    = &UserError{Msg: "the room was left or joined here since the preview; preview the invite again"}
	ErrTermsChanged   = &UserError{Msg: "the admin machine now shows different terms from those approved here; ask for a new invite"}
	ErrNoRecord       = &UserError{Msg: "the invite was accepted before, but this machine has no record of approving it; ask for a new invite"}
	ErrLinksChanged   = &UserError{Msg: "the invite's https:// link addresses are not the ones shown in the preview; preview the invite again"}
	ErrPreviewChanged = &UserError{Msg: "the invite was previewed again since the preview you approved; approve the latest preview"}
)

// Reasons a join ends without the room, besides the server's codes.
const (
	ReasonJoinNotMember = "the room's log was received, but it does not show this machine as a member"
	ReasonJoinMissing   = "the room's log was received, but an entry the admin machine accepted was not accepted here"
	ReasonJoinNoCreate  = "the admin machine's signed log does not start with the room's create entry"
	ReasonJoinLeft      = "the room was left or joined again here during the join"
	ReasonNotAccepted   = "the accept did not reach the admin machine: preview and accept the invite again"
	// ReasonJoinServerNotMember: the room is held here, and the admin
	// machine is not a member of it here, nor do its entries make it one
	// (F7). Nothing it sent was stored.
	ReasonJoinServerNotMember = "this machine holds the room, and the admin machine is not a member of it here; " +
		"nothing it sent was stored. Ask a current member for an invite, or leave the room here and join again"
	// ReasonJoinBadPage: a signed page with more entries or bytes than a
	// page holds (PROTOCOL 5.2), or one that says more follows but does
	// not move past the last page.
	ReasonJoinBadPage = "the admin machine's signed answer breaks the page limits or does not move on"
	// ReasonJoinTooLong: the signed answer of one join, over all its runs
	// since the daemon started, passed maxJoinPages pages or maxJoinBytes
	// bytes, took joinPagingMax of reading, or joinStallMax of reading
	// without a page that brought an entry this machine lacks. What
	// earlier pages committed stays; nothing more is read.
	ReasonJoinTooLong = "the admin machine's signed answer went past what one join reads " +
		"(256 pages, 256 MiB, 15 minutes, or 2 minutes without an entry this machine lacks)"
)

// maxJoinPending and maxJoinPendingBytes bound the entries a join keeps
// in memory, while the answering machine is not yet a member here, before
// it gives up (ReasonJoinServerNotMember). Entries held here already are
// not kept, so only what this machine lacks counts. Variables so tests
// can lower them.
var (
	maxJoinPending      = 4 * MaxJoinEntries
	maxJoinPendingBytes = 16 << 20
)

// The bounds of one join's signed answer, whatever the admin machine
// sends: pages and bytes read, the time reading may take, and the time it
// may take without a page that brings an entry this machine lacks. They
// count over every run (follow) of the join since the daemon started, not
// one run: a run cut short by an error or a 202 does not start them again
// (Joiner.runs). Time counts only while a run reads the answer, so the
// time between runs does not. Past one, the join ends refused
// (ReasonJoinTooLong). Variables so tests can lower them.
var (
	maxJoinPages  = 256
	maxJoinBytes  = 256 << 20
	joinPagingMax = 15 * time.Minute
	joinStallMax  = 2 * time.Minute
)

// joinTryAgain is how many new entries a join keeps, while the admin
// machine is not a member here, before it gives them all to the rooms
// again: each try checks every entry kept, under the rooms lock, so a
// page of one new entry does not cost a check of all of them. The last
// page, and one that passes a limit, are always tried.
const joinTryAgain = MaxJoinEntries / 4

// labelChanged is the reason a join is refused when the room is held here
// under a label other than the one the person approved (F12).
// Both are shown as ShownLabel shows them, so a stored label that reads
// as local is not named as this machine's room.
func (r *Rooms) labelChanged(room, held, approved string) string {
	return "the room is held here as " + Isolate(EscapeDisplay(r.ShownLabel(room, held))) + ", not " +
		Isolate(EscapeDisplay(r.ShownLabel(room, approved))) + " as the preview showed; the label of a room cannot change"
}

// acceptTries is how many times JoinAccept sends an accept that the
// admin machine answers 429 or 503, waiting its Retry-After (at most
// JoinRetryMax) between them.
const acceptTries = 3

// joinCodes are the refusal codes of PROTOCOL 5.3: nothing else a
// server sends is shown.
var joinCodes = []string{CodeBadSecret, CodeDeclined, CodeRevoked, CodeExpired, CodeRemoved}

// knownCode maps a server's error to one of joinCodes, or "refused".
func knownCode(s string) string {
	if slices.Contains(joinCodes, s) {
		return s
	}
	return "refused"
}

// JoinRefused is an invite the admin machine refused or that ended: Code
// is bad_secret, declined, revoked, expired, removed or refused.
type JoinRefused struct{ Code string }

func (e *JoinRefused) Error() string { return "the invite was refused: " + e.Code }

// JoinerOpts configures a Joiner.
type JoinerOpts struct {
	Name  string   // this machine's label, as the admin will list it
	Addrs []string // where members can reach this machine (optional, at most 8)
	// Sleep waits d or until ctx ends; default a timer. Tests inject one
	// that moves their clock.
	Sleep func(ctx context.Context, d time.Duration) error
}

// Joiner joins rooms on this machine.
type Joiner struct {
	r *Rooms
	t JoinTransport
	o JoinerOpts

	mu       sync.Mutex
	previews map[string]*previewed // by invite hash; holds the token only in memory
	// following holds one slot per invite hash: one caller at a time
	// accepts or follows a join, and a caller for another invite never
	// waits behind it.
	following map[string]chan struct{}
	// runs holds, by invite hash, the paging of each join still accepted:
	// the cursor, the entries kept and the bounds, carried from one run of
	// follow to the next. Only memory: a restart starts them again.
	runs map[string]*paging
}

type previewed struct {
	tok     core.Token
	preview Preview
	gen     int64 // the room's local generation when previewed
}

// Preview is what a person on the joiner confirms (PROTOCOL 5.3).
type Preview struct {
	State   string // previewed; accepted when a recorded join is waiting
	Room    string
	Label   string
	Create  string // the create entry id that will be pinned
	Role    string
	History bool
	// Member: this machine is a member already; role and history are
	// what it has, and approval returns the log and changes nothing.
	Member bool
	Admin  string // the admin's node id, checked against the token
	// AdminName is the name the admin machine gave itself: display only,
	// not part of ID, empty if it gave none or one that is not a label.
	AdminName string
	Expires   time.Time
	// ID identifies everything above but State (previewID): JoinAccept
	// takes it, so what is accepted is exactly what the person approved.
	ID string
}

// JoinOutcome is how a join stands: accepted (waiting for a person on the
// admin machine), previewed (the accept never arrived: Reason says so),
// signed (the room is held here), refused (Reason is the code or what
// failed here), expired or removed. A signed join reports the role and
// history permission this machine's own copy of the log gives it; Note
// says so when they differ from the preview (a change that landed since).
type JoinOutcome struct {
	State   string
	Room    string
	Reason  string
	Role    string
	History bool
	Note    string
}

// NewJoiner joins rooms over t.
func NewJoiner(r *Rooms, t JoinTransport, o JoinerOpts) *Joiner {
	if o.Sleep == nil {
		o.Sleep = func(ctx context.Context, d time.Duration) error {
			tm := time.NewTimer(d)
			defer tm.Stop()
			select {
			case <-tm.C:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	return &Joiner{r: r, t: t, o: o, previews: map[string]*previewed{},
		following: map[string]chan struct{}{}, runs: map[string]*paging{}}
}
