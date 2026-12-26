package node

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/wire"

	"github.com/wallter/a2p2/internal/core"
)

var ErrWrongKey = &UserError{Msg: wire.CodeWrongKey + ": the machine at the invite's address is not the admin the invite names; nothing was sent"}

var (
	ErrInviteUsed     = &UserError{"this invite was used on this machine already; ask for a new one", ErrorAlreadyDone}
	ErrNoPreview      = &UserError{Msg: "preview the invite first"}
	ErrRoomChanged    = &UserError{Msg: "the room was left or joined here since the preview; preview the invite again"}
	ErrTermsChanged   = &UserError{Msg: "the admin machine now shows different terms from those approved here; ask for a new invite"}
	ErrNoRecord       = &UserError{Msg: "the invite was accepted before, but this machine has no record of approving it; ask for a new invite"}
	ErrPreviewChanged = &UserError{Msg: "the invite was previewed again since the preview you approved; approve the latest preview"}
)

const (
	ReasonJoinNotMember = "the room's log was received, but it does not show this machine as a member"
	ReasonJoinMissing   = "the room's log was received, but an entry the admin machine accepted was not accepted here"
	ReasonJoinNoCreate  = "the admin machine's signed log does not start with the room's create entry"
	ReasonJoinLeft      = "the room was left or joined again here during the join"
	ReasonNotAccepted   = "the request did not reach the admin's computer: run a2p2 join again with the same invite"

	ReasonJoinServerNotMember = "this machine holds the room, and the admin machine is not a member of it here; " +
		"nothing it sent was stored. Ask a current member for an invite, or leave the room here and join again"

	ReasonJoinBadPage = "the admin machine's signed answer breaks the page limits or does not move on"

	ReasonJoinTooLong = "the admin machine's signed answer went past what one join reads " +
		"(256 pages, 256 MiB, 15 minutes, or 2 minutes without an entry this machine lacks)"
)

const (
	maxJoinPending      = 4 * wire.MaxJoinEntries
	maxJoinPendingBytes = 16 << 20
)

var (
	maxJoinPages  = 256
	maxJoinBytes  = 256 << 20
	joinPagingMax = 15 * time.Minute
	joinStallMax  = 2 * time.Minute
)

const joinTryAgain = wire.MaxJoinEntries / 4

func (r *Rooms) labelChanged(room, held, approved string) string {
	return "the room is held here as " + display.Isolate(display.EscapeDisplay(r.ShownLabel(room, held))) + ", not " +
		display.Isolate(display.EscapeDisplay(r.ShownLabel(room, approved))) + " as the preview showed; the label of a room cannot change"
}

var joinCodes = []string{wire.CodeBadSecret, wire.CodeDeclined, wire.CodeRevoked, wire.CodeExpired, wire.CodeRemoved}

func knownCode(s string) string {
	if slices.Contains(joinCodes, s) {
		return s
	}
	return "refused"
}

type JoinRefused struct{ Code string }

func (e *JoinRefused) Error() string { return JoinRefusedText(e.Code) }

const inviteWithdrawn = "the admin machine no longer accepts this invite; ask for a new one (a2p2 invite ROOM there)"

var refusedTexts = map[string]string{
	wire.CodeBadSecret: "the invite was refused: it was already used, or it is not the one that was made. " +
		"Each invite works once; ask for a new one (a2p2 invite ROOM there)",
	wire.CodeDeclined:    "the person on the admin machine declined the request; ask them, then join with a new invite",
	wire.CodeExpired:     "the invite has expired (30 minutes); ask for a new one (a2p2 invite ROOM there)",
	wire.CodeRevoked:     inviteWithdrawn,
	wire.CodeRemoved:     inviteWithdrawn,
	wire.CodeRateLimited: "the admin machine is limiting invites; try again in a minute",
}

// JoinRefusedText says why a join ended and what to do. reason is a code of the
// admin machine, or a sentence about what it sent.
func JoinRefusedText(reason string) string {
	if t := refusedTexts[reason]; t != "" {
		return t
	}
	return "the join failed: " + reason + "; ask for a new invite"
}

type JoinerOpts struct {
	Name  string
	Addrs func() []string

	Sleep func(ctx context.Context, d time.Duration) error
}

type Joiner struct {
	pendingLimit, pendingBytes int
	r                          *Rooms
	t                          wire.JoinTransport
	o                          JoinerOpts

	mu       sync.Mutex
	previews map[string]*previewed

	following map[string]chan struct{}

	runs map[string]*paging
}

type previewed struct {
	tok     core.Token
	preview Preview
	gen     int64
}

type Preview struct {
	State   string
	Room    string
	Label   string
	Create  string
	Role    string
	History bool

	Member bool
	Admin  string

	AdminName string
	Expires   time.Time

	ID string
}

type JoinOutcome struct {
	State   string
	Room    string
	Reason  string
	Role    string
	History bool
	Note    string
	Retry   time.Duration // with JoinLimited
}

// JoinLimited is the state of a join that the admin's computer puts off, as it
// takes few at a time: nothing is wrong, and the accept is to be sent again.
const JoinLimited = "limited"

func NewJoiner(r *Rooms, t wire.JoinTransport, o JoinerOpts) *Joiner {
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
	if o.Addrs == nil {
		o.Addrs = func() []string { return nil }
	}
	return &Joiner{pendingLimit: maxJoinPending, pendingBytes: maxJoinPendingBytes, r: r, t: t, o: o, previews: map[string]*previewed{},
		following: map[string]chan struct{}{}, runs: map[string]*paging{}}
}
