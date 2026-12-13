package node

// Rooms is the room log and membership on this machine (DESIGN
// sections 3, 5 and 7): one members.Machine per room, rebuilt on start by
// replaying the stored log in arrival batches, fed by one ingress function
// (Receive). Joining (Joiner) and pull (Exchange) both call Receive.
//
// This file holds Rooms and roomLog and the vocabulary every part uses;
// opening, the state, a room's own operations, the offers, the ingress,
// the staging and the cache are in the rooms_*.go files, named for what
// they do.

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

// Errors of the log operations.
var (
	ErrNoRoom = &UserError{"room not held here", ErrorNotFound}
	// ErrStaleGeneration: the room was left (or left and joined again)
	// since the caller looked; whatever it prepared is not applied.
	ErrStaleGeneration = store.ErrStaleGeneration
)

// Reasons an entry is invalid at ingress, before the membership machine
// (PROTOCOL section 3: S1 to S7 and V1 give core's codes).
const (
	CodeWrongRoom    = "wrong_room"    // R1
	CodeSecondCreate = "second_create" // C1
	CodeBadSignature = "bad_signature" // G1
	// ReasonKnownInvalid: the machine found the entry invalid before but
	// it was over the bound kept, so only the fact is known.
	ReasonKnownInvalid = "it was found invalid before"
	// ReasonOverLimit: the entry was not taken, because the room already
	// keeps as many entries of its kind as the bounds allow.
	ReasonOverLimit = "the room keeps as many invalid or refused entries as it allows; this one was not taken"
)

// Bounds on what a room keeps beyond its effective log. Fork evidence (an
// entry refused because its author signed another at its position) is
// bounded by members.Machine (8 per position) and is not counted here.
const (
	// MaxRefusedDependants: entries refused because an entry they had
	// seen was refused as a fork.
	MaxRefusedDependants = 256
	// MaxInvalidKept: entries the membership machine found invalid (bad
	// chain, invalid parent), kept so a replay judges their dependants
	// as before. Beyond it a further invalid entry is not taken at all.
	MaxInvalidKept = 256
	// MaxPendingRequests: requests this machine started that wait for a
	// person, per room: proposals, invite accepts and sends with files.
	// Requests raised to second another admin's entry are not counted
	// here, so another machine cannot fill this budget [F1].
	MaxPendingRequests = 32
	// MaxRaisedPerSigner: requests raised to second one admin's entries
	// that wait for a person, per room, kept for that admin while the
	// room-wide budget is contended. Past it an admin takes only places
	// no other admin's own budget needs (Rooms.raise). Its further
	// waiting entries stay in the log and are raised as the person
	// decides the earlier ones.
	MaxRaisedPerSigner = 4
	// MaxRaisedRequests: requests raised to second entries, from every
	// admin, that wait for a person, per room. The first removal of an
	// admin per signer and target is raised past it and not counted.
	MaxRaisedRequests = 32
)

// EntryResult is what ingress did with one received entry. ID is empty
// when the bytes did not parse.
type EntryResult struct {
	ID          string
	Disposition members.Disposition
	Reason      string
}

// testHook, set by a test, fails a step of ingress at a named point.
var testHook func(point string) error

func hookAt(point string) error {
	if testHook != nil {
		return testHook(point)
	}
	return nil
}

// Rooms holds the membership of every room with a log on this machine.
type Rooms struct {
	m *Machine
	// stateVer counts the changes to states (setState): a decision made
	// on text built from them checks it has not moved (Surface.Confirm).
	stateVer atomic.Uint64
	// testKey, if set (tests only, under mu), is where keyFor looks last:
	// the keys of machines a test admits without the join exchange. Nil in
	// the binary: a key comes only from a log or an invite (D78).
	testKey func(node string) *core.PublicKey
	// mu serialises every change to membership, every decision on a
	// request and every record placed through ReceiveRecord, so that what
	// a room's machine decided and what the store holds never diverge.
	mu    sync.Mutex
	rooms map[string]*roomLog
	// fmu guards fronts, each room's reading frontier for Machine.fronts.
	// It is taken alone, inside store transactions too, never with mu
	// waited for.
	fmu    sync.Mutex
	fronts map[string]readFront
	// smu guards states, each held room's membership as its machine last
	// decided it, for State. It is a leaf like fmu: taken alone, under mu
	// (where states changes) or under the store's file lock (a gate's
	// prepare reads State), and nothing is waited for while it is held.
	// So State never waits for mu, which is what keeps the file lock
	// from ever waiting for mu (K4; the lock order is in store.Store).
	smu    sync.Mutex
	states map[string]members.State
	// current, under smu, is the set of node ids that are a member of
	// some held room in states, this machine's own excluded: what
	// IsCurrentMember answers, rebuilt wherever states changes.
	current map[string]bool
	// kmu guards keys, every composite key a held room's kept entries
	// carry and this machine's own (KeyOf). A leaf: taken under mu, or
	// alone, and nothing is waited for while it is held.
	kmu  sync.Mutex
	keys core.KeySet
	// pubs, under smu, is per room a count raised when a commit that may
	// change the room's membership begins and again once its state is
	// published (odd: in between), so that a reader that pairs the
	// store's change count with State can tell a membership committed
	// but not yet published (L1). Only ingest opens one, and nothing it
	// does inside waits for the store's file lock; so a reader may wait
	// for one to end under that lock.
	pubs map[string]*publication
	// files, set by NewFiles, is the machine's attachment part (nil: none).
	files *Files
	// reached, set by NewExchange before any request is served, is per
	// peer when room was last exchanged with (OnlyReached; nil: none).
	reached func(room string) map[string]time.Time
	// quarantined, under smu, holds the rooms whose stored log did not
	// load or replay, by room id. Such a room is not in rooms: it is not
	// served or pulled, writes to it are refused (setAsideErr), and
	// setting it aside deletes nothing. A person sees it in status and
	// doctor, and may leave it unless it is the local room.
	quarantined map[string]Quarantine
	// signs counts membership entries signed (create entries excluded);
	// tests read it.
	signs int
}

// roomLog is one room's membership as this machine holds it. Nothing in it
// changes until the store has committed what changed it.
type roomLog struct {
	id, label, createID string
	gen                 int64
	mach                *members.Machine
	ents                map[string]*core.VerifiedEntry // kept: accepted, held, refused, invalid
	state               map[string]store.LogRow        // state, reason and arrival of each (no bytes)
	st                  members.State
	perm                string // own membership and permission, to see it change
	cache               map[string]store.RoomMember
	// pulled: since the daemon started, this machine has caught up with
	// the room's log from a current member (an exchange whose advertised
	// heads are all accepted here, or a completed join), or it created
	// the room (DESIGN section 3). See maySign.
	pulled bool
	// raiseDue: raising the room's waiting entries failed after a decision
	// or at start; the room's next batch or unchanged pull tries again.
	raiseDue bool
}
