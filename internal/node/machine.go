package node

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

type UserError struct {
	Msg  string
	Code string
}

func (e *UserError) Error() string { return e.Msg }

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

// NotAddressed reports the refusal ErrAckNotAddressed, as Ack returns it.
func NotAddressed(err error) bool {
	var got, want *UserError
	return errors.As(err, &got) && errors.As(ErrAckNotAddressed, &want) && got == want
}

func userErr(format string, a ...any) error { return &UserError{Msg: errorf(format, a...)} }

func codedErr(code, format string, a ...any) error {
	return &UserError{Msg: errorf(format, a...), Code: code}
}

const MaxErrorEcho = 200

func errorf(format string, a ...any) string {
	for i, v := range a {
		if s, ok := v.(string); ok && len(s) > MaxErrorEcho {
			a[i] = cutEcho(s)
		}
	}
	return fmt.Sprintf(format, a...)
}

func cutEcho(s string) string {
	n := MaxErrorEcho
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return fmt.Sprintf("%s...(%d more bytes)", s[:n], len(s)-n)
}

func writeErr(err error) error {
	var r *core.Refusal
	if !errors.As(err, &r) {
		return err
	}
	switch {
	case r.Code == core.CodeTooLarge && r.Field == "body":
		return codedErr(ErrorTooLarge, "the message is too long: its text and choices may take at most %d bytes together. "+
			"Shorten it, split it into several messages, or send the text as a file", core.MaxBodyBytes)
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

var (
	ErrNotHeld      = &UserError{"record not held here", ErrorNotFound}
	ErrNotAllowed   = &UserError{"not allowed", ErrorNotAllowed}
	ErrUnknownAgent = &UserError{"agent not registered", ErrorNotRegistered}
)

var (
	ErrAckNotMessage   = refuse(ErrorInvalid, "that id is a report, withdrawal or replacement, not a message")
	ErrAckOwn          = refuse(ErrorNotAllowed, "you wrote this message; only its readers report handling it")
	ErrAckNotAddressed = refuse(ErrorNotAllowed, "this message is not addressed to you; reply to it instead")
	ErrAckNotShown     = refuse(ErrorNotShown, "you have not been shown this message's text yet: read it first "+
		"(inbox, or its thread, recent or skipped view)")
	ErrAckCut = refuse(ErrorNotShown, "you have only the start of this message's text: read it whole first "+
		"(inbox with its thread) before you report it handled")
	ErrAckTextChanged = refuse(ErrorNotShown, "this message has new text since you were shown it: read it again "+
		"(inbox, or its thread view) before you report it handled")
	ErrReplyTextChanged = refuse(ErrorNotShown, "the message you reply to has new text since you were shown it: "+
		"read it again (inbox, or its thread view) before you answer it")
	ErrAckTextPending = refuse(ErrorNotShown, "this message has new text that has not arrived here yet: "+
		"read it again once it has (inbox, or its thread view) before you report it handled")
	ErrReplyTextPending = refuse(ErrorNotShown, "the message you reply to has new text that has not arrived "+
		"here yet: read it again once it has (inbox, or its thread view) before you answer it")
)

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

func sawText(v *roomView, agent string, t *rec) (bool, error) {
	_, read, err := v.rd.Read(agent, v.room, t.id)
	if err != nil || read {
		return read, err
	}
	return v.rd.ShownText(agent, v.room, t.id)
}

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

type MachineOpts struct {
	Now  func() time.Time
	Rand func([]byte)

	// Running is how long the process has run, by a clock that nobody can set.
	// Without it a Now that is given is taken as right.
	Running func() time.Duration
}

type Machine struct {
	testHook func(point string) error
	keepHook func()

	ID string

	st   *store.Store
	key  *core.PrivateKey
	now  func() time.Time
	rand func([]byte)

	rooms *Rooms

	mu sync.Mutex

	out    map[string]string
	parted map[string]bool // the open stream leaves out own records dated far ahead

	pruneDue atomic.Bool
	clock    steadyClock
	others   otherClocks

	fronts func() map[string]readFront

	filesChanged func(ctx context.Context, room string)

	locked func(fn func() error) error

	setAside func(room string) error

	wakes roomWakes
	mail  mailIndex
}

type readFront struct {
	From    map[string][]string
	All     bool
	Unknown bool
	perm    members.Permission
}

func (m *Machine) undecided(rd *store.Reader) (map[[2]string]bool, error) {
	return m.headsNotHeld(rd, true)
}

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

func NewMachine(st *store.Store, key *core.PrivateKey, o MachineOpts) *Machine {
	m := &Machine{ID: key.NodeID(), st: st, key: key,
		now: o.Now, rand: o.Rand, out: map[string]string{}, parted: map[string]bool{}}
	if st != nil {
		st.BindLocalNode(m.ID)
	}
	if m.now == nil {
		start := time.Now()
		m.now, o.Running = time.Now, func() time.Duration { return time.Since(start) }
	}
	m.clock.now, m.clock.running = m.now, o.Running
	if m.rand == nil {
		m.rand = func(b []byte) { _, _ = rand.Read(b) }
	}
	return m
}
