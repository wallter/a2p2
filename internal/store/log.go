package store

import (
	"errors"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

const (
	LogAccepted = "accepted"
	LogHeld     = "held"
	LogRefused  = "refused"
	LogInvalid  = "invalid"
)

const (
	RequestPending  = "pending"
	RequestApproved = "approved"
	RequestDeclined = "declined"
	RequestFailed   = "failed"
)

var ErrStaleGeneration = errors.New("room generation changed")

var ErrLeft = errors.New("room was left")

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

	Arrival int64
}

type RoomMember struct {
	Node     string
	Member   bool
	Admin    bool
	Admitted bool
	Name     string
}

type Request struct {
	ID   string
	Kind string

	Action  string
	Room    string
	Node    string
	Name    string
	Role    string
	History bool

	Seconds   string
	Created   time.Time
	State     string
	DecidedAt time.Time
	Entries   string
	Reason    string

	Admins int

	NotCaughtUp bool

	Deadline time.Time

	Draft string
	Terms string

	Allowance string
	AllowedBy string

	Cap int
}

type LogRoom struct {
	ID       string
	Label    string
	CreateID string
	Gen      int64
	Left     bool
}

type TextAccess int

const (
	TextReadable TextAccess = iota
	TextHidden

	TextUndecided
)

type Access struct {
	Readable func(author string, f core.RecordFields, id string) (TextAccess, error)

	Frontier func(Stream) (int64, error)
}

type LogBatch struct {
	Room string

	Gen int64

	New     []LogRow
	Changed []LogRow
	Gone    []string

	Members     []RoomMember
	MembersGone []string
	// Lost names those whose membership ended with this batch, also if it admits
	// them again: Members then has them too.
	Lost []string

	Requests []Request
	Complete string
	Entries  string

	Fail       []string
	FailReason string

	NotCaughtUp bool

	Under *Under

	Access func(*Reader) (Access, error)
	Now    time.Time

	Clock func() time.Time
}
