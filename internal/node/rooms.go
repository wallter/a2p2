package node

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

var (
	ErrNoRoom = &UserError{"room not held here", ErrorNotFound}

	ErrStaleGeneration = store.ErrStaleGeneration
)

const (
	CodeWrongRoom    = "wrong_room"
	CodeSecondCreate = "second_create"
	CodeBadSignature = "bad_signature"

	ReasonKnownInvalid = "it was found invalid before"

	ReasonOverLimit = "the room keeps as many invalid or refused entries as it allows; this one was not taken"
)

const (
	MaxRefusedDependants = 256

	MaxInvalidKept = 256

	MaxPendingRequests = 32

	MaxRaisedPerSigner = 4

	MaxRaisedRequests = 32
)

type EntryResult struct {
	ID          string
	Disposition members.Disposition
	Reason      string
}

var testHook func(point string) error

func hookAt(point string) error {
	if testHook != nil {
		return testHook(point)
	}
	return nil
}

type Rooms struct {
	m *Machine

	stateVer atomic.Uint64

	testKey func(node string) *core.PublicKey

	mu    sync.Mutex
	rooms map[string]*roomLog

	fmu    sync.Mutex
	fronts map[string]readFront

	smu          sync.Mutex
	states       map[string]members.State
	idCacheReady bool
	idCache      map[string]bool

	pubs map[string]*publication

	files *Files

	reached func(room string) map[string]time.Time

	quarantined map[string]Quarantine

	signs int
}

type roomLog struct {
	id, label, createID string
	gen                 int64
	mach                *members.Machine
	ents                map[string]*core.VerifiedEntry
	state               map[string]store.LogRow
	st                  members.State
	perm                string
	cache               map[string]store.RoomMember

	pulled bool

	raiseDue bool
}
