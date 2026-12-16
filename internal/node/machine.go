// Package node is the daemon's behaviour: signed records and how they are
// read (Machine), the room log, requests and invites (Rooms), joining
// (Joiner, JoinServer), the pull exchange and its scheduler (Exchange,
// Scheduler) and the surfaces' thin layer (Surface). It knows nothing about
// HTTP, MCP or TLS; the local API, the MCP shim and the peer transport are
// thin layers over it.
package node

// Machine is the behaviour for the rooms and agents on this machine:
// writing signed records and reading them (DESIGN sections 2 and 6,
// rules [R2], [R4], [R6], [R7] of internal/model/delivery).

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

// UserError is a mistake by the caller (unknown room, bad argument). Layers
// above map it to a 4xx / tool error instead of an internal failure. Code is
// one of ErrorCodes; empty means invalid_request.
type UserError struct {
	Msg  string
	Code string
}

func (e *UserError) Error() string { return e.Msg }

// ackRefusal is a user error that says why something is not allowed: it is a
// *UserError to errors.As and ErrNotAllowed to errors.Is.
type ackRefusal struct{ UserError }

func (r *ackRefusal) Is(target error) bool { return target == ErrNotAllowed }

func (r *ackRefusal) As(target any) bool {
	if p, ok := target.(**UserError); ok {
		*p = &r.UserError
		return true
	}
	return false
}

func refuse(code, msg string) error { return &ackRefusal{UserError{msg, code}} }

func userErr(format string, a ...any) error { return &UserError{Msg: errorf(format, a...)} }

// codedErr is userErr with a code from ErrorCodes.
func codedErr(code, format string, a ...any) error {
	return &UserError{Msg: errorf(format, a...), Code: code}
}

// MaxErrorEcho is the most bytes of one string an error repeats: a
// caller's input, such as an unknown room's name, can be any length, and
// a refusal is a tool result that no budget bounds (D74).
const MaxErrorEcho = 200

// errorf is fmt.Sprintf with every string argument longer than
// MaxErrorEcho cut, between characters, and marked.
func errorf(format string, a ...any) string {
	for i, v := range a {
		if s, ok := v.(string); ok && len(s) > MaxErrorEcho {
			a[i] = cutEcho(s)
		}
	}
	return fmt.Sprintf(format, a...)
}

// cutEcho is the start of s within MaxErrorEcho bytes, cut between
// characters, and how many bytes were left out.
func cutEcho(s string) string {
	n := MaxErrorEcho
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return fmt.Sprintf("%s...(%d more bytes)", s[:n], len(s)-n)
}

// writeErr says in plain words why a message could not be written and
// what to do, without the protocol's rule codes.
func writeErr(err error) error {
	var r *core.Refusal
	if !errors.As(err, &r) {
		return err
	}
	switch {
	case r.Code == core.CodeTooLarge && r.Field == "body":
		return codedErr(ErrorTooLarge, "the message is too long: its text and choices may take about 16 KB (%d bytes). "+
			"Shorten it, or split it into several messages", core.MaxBodyBytes)
	case r.Code == core.CodeTooManyHeads && r.Field == "links":
		return codedErr(ErrorTooLarge, "too many branches of this machine's history in this room to start a new stream. Ask the room admin for help after a restore")
	case r.Code == core.CodeTooManyHeads:
		return codedErr(ErrorTooLarge, "the first record's header cannot fit the room history links and message details. Check for repeated restores")
	case r.Code == core.CodeTooLarge:
		return codedErr(ErrorTooLarge, "the message header is too large. For a long recipient list, split the intended recipients into smaller groups")
	case r.Field == "to":
		return codedErr(ErrorTooLarge, "the recipient list does not fit. Split the intended recipients into smaller groups")
	case r.Field == "text" || r.Field == "choices":
		return userErr("the %s is not valid UTF-8 text; send plain text", r.Field)
	}
	return userErr("the message could not be written (%s)", r.Code)
}

// Errors of the record operations. All are user errors.
var (
	ErrNotHeld      = &UserError{"record not held here", ErrorNotFound}
	ErrNotAllowed   = &UserError{"not allowed", ErrorNotAllowed}
	ErrUnknownAgent = &UserError{"agent not registered", ErrorNotRegistered}
)

// Why Handled refused: each is ErrNotAllowed, and says what the agent can
// do about it (D5's rule does not change; only the reason is told).
var (
	ErrAckNotMessage   = refuse(ErrorInvalid, "that id is a report, withdrawal or replacement, not a message")
	ErrAckOwn          = refuse(ErrorNotAllowed, "you wrote this message; only its readers report handling it")
	ErrAckNotAddressed = refuse(ErrorNotAllowed, "this message is not addressed to you and did not ask for handled reports "+
		"(ask_handled); reply to it instead")
	ErrAckNotShown = refuse(ErrorNotShown, "you have not been shown this message's text yet: read it first "+
		"(inbox, or its thread, recent or skipped view)")
	ErrAckTextChanged = refuse(ErrorNotShown, "this message has new text since you were shown it: read it again "+
		"(inbox, or its thread view) before you report it handled")
	ErrReplyTextChanged = refuse(ErrorNotShown, "the message you reply to has new text since you were shown it: "+
		"read it again (inbox, or its thread view) before you answer it")
	ErrAckTextPending = refuse(ErrorNotShown, "this message has new text that has not arrived here yet: "+
		"read it again once it has (inbox, or its thread view) before you report it handled")
	ErrReplyTextPending = refuse(ErrorNotShown, "the message you reply to has new text that has not arrived "+
		"here yet: read it again once it has (inbox, or its thread view) before you answer it")
)

// currentVersion is the version of message t that an answer must have
// been shown, or "" when nothing is to be checked. The rule, the same for
// a handled report and a reply that names its version (and in the
// delivery model's Handle): a withdrawn message, or one whose own text is
// not here, has none, since no text of it remains to show. Otherwise a
// replacement whose text is missing here is waited for, as the inbox and
// thread views wait (pending); the version is then the newest replacement
// held with text, or the message itself while it is live. A message
// whose text expired has none for an agent that confirmed no text of it
// from its inbox, since only the inbox shows such an agent the replace
// notice; thread, recent and history show the expired notice alone. It
// has none either when its newest text expired: no live replacement is
// held, or the newest replacement's text expired, and every view then
// shows the message as expired (currentText).
func currentVersion(v *roomView, agent string, t *rec) (ver string, pending bool, err error) {
	switch t.reason {
	case store.ReasonLive:
	case store.ReasonExpired:
		saw, err := confirmedText(v, agent, t.id)
		if err != nil || !saw {
			return "", false, err
		}
	default:
		return "", false, nil
	}
	_, cur, wait, err := v.currentText(t)
	switch {
	case err != nil:
		return "", false, err
	case wait != nil:
		return "", true, nil
	case cur.reason != store.ReasonLive:
		return "", false, nil
	}
	return cur.id, false, nil
}

// sawText says whether a read showed agent some text of message t:
// confirmed from the inbox, or shown by any read (an inbox listing, a
// thread, recent or skipped view) [R7].
func sawText(v *roomView, agent string, t *rec) (bool, error) {
	_, read, err := v.rd.Read(agent, v.room, t.id)
	if err != nil || read {
		return read, err
	}
	return v.rd.ShownText(agent, v.room, t.id)
}

// checkedVersion returns the live version, refusing pending text and any
// mismatch with a version the caller named.
func checkedVersion(v *roomView, agent string, t *rec, version string, changed, pending error) (string, error) {
	ver, wait, err := currentVersion(v, agent, t)
	switch {
	case err != nil:
		return "", err
	case wait:
		return "", pending
	case ver != "" && version != "" && version != ver:
		return "", changed
	}
	return ver, nil
}

// shownCurrent also requires a read that showed the agent this version.
func shownCurrent(v *roomView, agent string, t *rec, version string, changed, pending error) (string, error) {
	ver, err := checkedVersion(v, agent, t, version, changed, pending)
	if err != nil || ver == "" {
		return "", err
	}
	ok, err := v.rd.ShownVersion(agent, v.room, t.id, ver)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", changed
	}
	return ver, nil
}

// confirmedText says whether agent confirmed a version of message msg's
// text from its inbox (its own entry, or a replace notice of it), the
// case seenVersion counts and the delivery model's seenMsg holds.
func confirmedText(v *roomView, agent, msg string) (bool, error) {
	rs, err := v.rd.ReadsOf(agent, v.room, msg)
	if err != nil {
		return false, err
	}
	for _, r := range rs {
		if r.Version != "" {
			return true, nil
		}
	}
	return false, nil
}

// MachineOpts injects the clock and randomness, so tests are deterministic.
type MachineOpts struct {
	Now  func() time.Time
	Rand func([]byte) // fills b with random bytes; default crypto/rand
}

// Machine writes and reads records for this machine's agents.
type Machine struct {
	ID string // node id: 64 hex, SHA-384 of the composite public key (PROTOCOL section 0)

	st   *store.Store
	key  *core.PrivateKey
	now  func() time.Time
	rand func([]byte)

	// mu guards out. Every decision a write makes happens inside the
	// store's write transaction, so mu only keeps out consistent.
	mu sync.Mutex
	// out is, per room, the epoch of the stream this run of the daemon
	// writes [R2]. It is not durable: a new Machine (a daemon start) begins
	// a new stream.
	out map[string]string

	// pruneDue is set when a read found text past retention that is not yet
	// marked expired; the daemon runs Prune when it sees it (PruneDue).
	pruneDue atomic.Bool

	// fronts, set by OpenRooms, is this machine's reading frontier in each
	// room with a log (see readFront).
	fronts func() map[string]readFront
	// filesChanged, set by NewFiles, applies the file rules [F1] to a
	// room after something that may change which file may be kept.
	filesChanged func(ctx context.Context, room string)
	// locked, set by OpenRooms, runs fn with no membership change and no
	// frontier published meanwhile, so that Prune reads the frontier and
	// writes expiry as one decision.
	locked func(fn func() error) error
	// setAside, set by OpenRooms, refuses a write to a room set aside
	// (Rooms.Quarantined): its record would be signed and never served.
	setAside func(room string) error

	// wakes is touched for a room after each write that can change its
	// summary or log (wake.go).
	wakes  roomWakes
	routes inboxRoutes
}

// readFront is this machine's reading frontier in a room: per author, the
// from heads of its grants (readFrom), and whether it may read all text.
// While a head of an author is not held, the cursors of its streams are
// not seeded yet: reading holds back those streams without a cursor
// (roomView.unseeded); without all text readable their text is also
// undecided (access.go) and missing text of the author does not expire
// (undecided).
//
// The frontier of a room set aside (Rooms.Quarantined) is not known:
// Unknown is set, and every author's missing text is undecided and every
// stream without a cursor is held back.
type readFront struct {
	From    map[string][]string
	All     bool
	Unknown bool
	perm    members.Permission // the permission it comes from
}

// undecided lists the (room, author) pairs with a head of this machine's
// reading frontier not held: whether it may read their text is undecided.
// Every author of a room whose frontier is not known (set aside) is.
func (m *Machine) undecided(rd *store.Reader) (map[[2]string]bool, error) {
	return m.headsNotHeld(rd, true)
}

// unadmitted lists the (room, author) pairs whose admission head this
// machine does not hold yet, in rooms whose frontier is known: the streams
// a registration leaves for the frontier seeding (Register). A room set
// aside is not among them: its frontier is not known, so its streams are
// seeded at the current end as for any registration, and nothing would
// seed them when it opens again.
func (m *Machine) unadmitted(rd *store.Reader) (map[[2]string]bool, error) {
	return m.headsNotHeld(rd, false)
}

func (m *Machine) headsNotHeld(rd *store.Reader, unknown bool) (map[[2]string]bool, error) {
	if m.fronts == nil {
		return nil, nil
	}
	out := map[[2]string]bool{}
	for room, f := range m.fronts() {
		if f.Unknown && !unknown {
			continue
		}
		if f.Unknown {
			ss, err := rd.Streams(room)
			if err != nil {
				return nil, err
			}
			for _, s := range ss {
				out[[2]string{room, s.Author}] = true
			}
			continue
		}
		if f.All {
			continue
		}
		for author, heads := range f.From {
			u, err := headsMissing(rd, room, author, heads)
			if err != nil {
				return nil, err
			}
			if u {
				out[[2]string{room, author}] = true
			}
		}
	}
	return out, nil
}

// headsMissing reports whether some head of author is not held in room.
func headsMissing(rd *store.Reader, room, author string, heads []string) (bool, error) {
	for _, head := range heads {
		h, ok, err := rd.Record(room, head)
		if err != nil {
			return false, err
		}
		if !ok || h.Record.Author() != author {
			return true, nil
		}
	}
	return false, nil
}

// NewMachine returns the record behaviour over st for the node whose key is
// key. The daemon calls Prune once at start.
func NewMachine(st *store.Store, key *core.PrivateKey, o MachineOpts) *Machine {
	m := &Machine{ID: key.NodeID(), st: st, key: key,
		now: o.Now, rand: o.Rand, out: map[string]string{}}
	if m.now == nil {
		m.now = time.Now
	}
	if m.rand == nil {
		m.rand = func(b []byte) { _, _ = rand.Read(b) }
	}
	return m
}
