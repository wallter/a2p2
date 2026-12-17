package members

import (
	"errors"
	"fmt"

	"github.com/wallter/a2p2/internal/core"
)

func signedID(e entry) string {
	if e.src == nil {
		return ""
	}
	return e.src.ID()
}

var daemon = func() ruleSet {
	r := final
	r.id = signedID
	return r
}()

func fromCore(c *core.VerifiedEntry) entry {
	f := c.Fields()
	return entry{
		ID: c.ID(), Author: c.Author(), Seq: f.Seq, Prev: f.Prev, Parents: f.Parents,
		Kind: entryKind(f.Kind), Target: f.Target, History: f.History, From: f.From,
		src: c, room: f.Room, size: len(c.Header()) + len(c.Sig()),
	}
}

func isEntry(c *core.VerifiedEntry) bool { return c != nil && c.ID() != "" }

func NewMachine(root *core.VerifiedEntry) (*Machine, error) {
	if !isEntry(root) {
		return nil, errors.New("members: " + ReasonNotVerified)
	}
	if root.Fields().Kind != core.EntryCreate {
		return nil, errors.New("members: a room's root must be its create entry")
	}
	return newMachine(daemon, fromCore(root)), nil
}

func (m *Machine) Receive(es ...*core.VerifiedEntry) []Result {
	in := make([]entry, 0, len(es))
	var pre []Result
	for _, c := range es {
		if !isEntry(c) {
			pre = append(pre, Result{"", Invalid, ReasonNotVerified})
			continue
		}
		in = append(in, fromCore(c))
	}
	return append(pre, m.receive(in...)...)
}

func (m *Machine) Offer() []*core.VerifiedEntry {
	var out []*core.VerifiedEntry
	for _, e := range m.offer() {
		if e.src != nil {
			out = append(out, e.src)
		}
	}
	return out
}

// INVARIANT: pure function of the entry set (no arrival order, clock, or I/O); every machine gets the same State, and Machine.State() == ResolveRoom(accepted).
func ResolveRoom(root string, es []*core.VerifiedEntry) (State, error) {
	if root == "" {
		return State{}, errors.New("members: ResolveRoom needs the room's create id")
	}
	in := make([]entry, 0, len(es))
	for i, c := range es {
		if !isEntry(c) {
			return State{}, fmt.Errorf("members: entry %d: %s", i, ReasonNotVerified)
		}
		in = append(in, fromCore(c))
	}
	return daemon.resolveRoom(root, in), nil
}
