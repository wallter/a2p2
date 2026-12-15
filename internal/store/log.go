package store

// The room log, the member cache derived from it, and requests waiting for
// a person (DESIGN sections 3, 5 and 7; PROTOCOL section 8). This
// is migration 3 and the methods over it. This file holds the
// vocabulary; applying the log is in log_apply.go, reading it in
// log_read.go and the requests in log_requests.go.

import (
	"errors"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// States of a stored log entry. Dropped entries are not kept. Invalid ones
// are kept only so that a replay judges their dependants as before: they
// reserve nothing and are never passed on.
const (
	LogAccepted = "accepted"
	LogHeld     = "held"
	LogRefused  = "refused"
	LogInvalid  = "invalid"
)

// States of a request.
const (
	RequestPending  = "pending"
	RequestApproved = "approved" // confirmed, revalidated, signed and applied
	RequestDeclined = "declined" // nothing signed
	RequestFailed   = "failed"   // confirmed, but no longer valid: nothing signed
)

// ErrStaleGeneration is returned when a write was prepared under a room
// generation that is no longer current: the room was left (or left and
// joined again) since. Nothing is written.
var ErrStaleGeneration = errors.New("room generation changed")

// ErrLeft is returned for a room this machine has left.
var ErrLeft = errors.New("room was left")

// LogRow is one stored log entry. Header and Sig are the signed bytes
// exactly as received.
type LogRow struct {
	ID     string
	Author string
	Seq    int64
	Header []byte
	Sig    []byte
	State  string
	Reason string
	Batch  int64
	Pos    int
	// Arrival is the entry's position in its room, allocated once when it
	// is stored and never reused (the join exchange pages by it).
	Arrival int64
}

// RoomMember is one row of the member cache.
type RoomMember struct {
	Node     string
	Member   bool
	Admin    bool
	Admitted bool
	Name     string
}

// Request is a change waiting for a person (P3).
type Request struct {
	ID   string
	Kind string // the entry kind: add, remove, admin
	// Action is exactly what is approved: admit, admit_admin, promote or
	// remove; with Role (member, admin, or empty for a removal) and History.
	Action  string
	Room    string
	Node    string // the target
	Name    string
	Role    string
	History bool
	// Seconds is the entry by another admin this request would match,
	// when it was raised by that entry rather than proposed here.
	Seconds   string
	Created   time.Time
	State     string
	DecidedAt time.Time
	Entries   string // the entry signed on approval
	Reason    string // why it failed
	// Admins is the number of admins the room had when a request that
	// makes an admin was raised here (0: not recorded).
	Admins int
	// NotCaughtUp: approved before this machine had caught up with the
	// room's log since it started, on the person's explicit override.
	NotCaughtUp bool
	// Deadline, for a request an invite raised, is the invite's expiry
	// (read from the invite while the request is pending).
	Deadline time.Time
	// Draft and Terms, for a send with files (kind RequestSendFiles): the
	// stored SendDraft, as JSON, and the SHA-384 of what the person
	// approves (PROTOCOL 10.6).
	Draft string
	Terms string
	// Allowance is the permission this was decided under (D98), empty when
	// a person decided, and AllowedBy the label of the agent that used it.
	Allowance string
	AllowedBy string
	// Cap, if above zero, is checked when a request this machine started
	// (Seconds empty) is created, in the same transaction: it fails with
	// ErrTooManyPending while Cap such requests wait in the room. Not
	// stored.
	Cap int
}

// LogRoom is a room as the log path sees it.
type LogRoom struct {
	ID       string
	Label    string
	CreateID string
	Gen      int64
	Left     bool
}

// TextAccess is whether this machine may hold a record's text.
type TextAccess int

const (
	TextReadable TextAccess = iota
	TextHidden              // permanently, under the current permission: not_admitted
	// TextUndecided: the permission cannot be decided yet (a frontier
	// head is not held). The text is not held, but the record is missing,
	// not not_admitted, so a reader waits at it instead of passing it.
	TextUndecided
)

// Access is how membership changes what this machine holds of a room's
// records, applied inside the same transaction as the change.
type Access struct {
	// Readable, if set, re-decides the text of every record whose text is
	// held, missing or not admitted: hidden text is dropped (not_admitted);
	// undecided text is dropped and the record is missing; a record not
	// admitted that is readable or undecided now becomes missing, for a
	// holder to repair. Expired and withdrawn text is never touched.
	Readable func(author string, f core.RecordFields, id string) (TextAccess, error)
	// Frontier, if set, starts every registered agent's reading of each
	// held stream at Frontier(stream) when it has no cursor there yet (the
	// seedCursors hook): the admission frontier of a machine admitted
	// without history.
	Frontier func(Stream) (int64, error)
}

// LogBatch is what one arrival of log entries changes, written in one
// transaction.
type LogBatch struct {
	Room string
	// Gen, if not zero, must be the room's current generation.
	Gen int64
	// New are the entries that arrived in this batch and were kept, in
	// arrival order; Changed are earlier rows whose state changed; Gone
	// are earlier rows no longer kept (dropped or found invalid).
	New     []LogRow
	Changed []LogRow
	Gone    []string
	// Members are written into the member cache (inserted or replaced);
	// MembersGone are removed from it.
	Members     []RoomMember
	MembersGone []string
	// Requests are created; Complete, if set, is the request this batch
	// approves (its signed entry is in New), with Entries naming it.
	Requests []Request
	Complete string
	Entries  string
	// Fail are pending requests recorded as failed with FailReason (a
	// request raised to second an entry that no longer waits). One no
	// longer pending is left as it is.
	Fail       []string
	FailReason string
	// NotCaughtUp records, with Complete, that the person approved it
	// before the room's log was caught up with (ConfirmOpts).
	NotCaughtUp bool
	// Under, with Complete, approves it under a permission instead of by a
	// person (D98): its rule is checked and its place taken in this
	// transaction, and an error from the rule writes nothing.
	Under *Under
	// Access, if set, is called after the rows are written, with a Reader
	// over the same transaction.
	Access func(*Reader) (Access, error)
	Now    time.Time
	// Clock, if set, is read inside the transaction and replaces Now, so
	// an approval is judged against its invite's expiry when it is written.
	Clock func() time.Time
}
