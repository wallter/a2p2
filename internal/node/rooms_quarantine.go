package node

// Opening every room's log from the store, and setting a room aside
// when its stored log cannot be used.

import (
	"context"
	"errors"
	"fmt"
)

// Quarantine is a room set aside because its stored log does not load or
// replay under this version's rules.
type Quarantine struct {
	Room, Label string
	Reason      string
}

// QuarantineText is what a person is told about a room set aside.
const QuarantineText = "set aside: its stored log does not load in this version of a2p2. " +
	"It is not served or pulled, nothing can be sent to it or marked seen in it, and setting it aside deleted nothing"

// QuarantineFix is what a person can do about room id set aside; local
// says it is this machine's local room, which cannot be left.
func QuarantineFix(id string, local bool) string {
	if local {
		return "run the a2p2 version that stored it; the local room cannot be left"
	}
	return "run the a2p2 version that stored it, or a2p2 room leave " + id + " to delete it here and join it again"
}

// setAsideErr refuses a write to a room set aside.
func (r *Rooms) setAsideErr(room string) error {
	if !r.isQuarantined(room) {
		return nil
	}
	return codedErr(ErrorNotAllowed, "the room is %s; nothing was changed (a2p2 doctor says what to do)", QuarantineText)
}

// loadFault is why a room's stored log cannot be used: the room is set
// aside (Quarantine), and the other rooms open.
type loadFault struct{ msg string }

func (e *loadFault) Error() string { return e.msg }

func faultf(format string, a ...any) error { return &loadFault{fmt.Sprintf(format, a...)} }

// OpenRooms rebuilds the membership of every room with a log from the
// store, replaying each room's log in its arrival batches, and refreshes
// the member cache from the result. A room whose stored log does not
// parse, verify or replay as it was decided is set aside (Quarantined),
// not opened, and the other rooms open: one room's log never stops the
// daemon starting. Requests the logs raise that are not stored yet (a
// budget was full when the entry arrived) are raised now, or at the room's
// next batch or pull if that fails.
func OpenRooms(ctx context.Context, m *Machine) (*Rooms, error) {
	r := &Rooms{m: m, rooms: map[string]*roomLog{}, fronts: map[string]readFront{}}
	m.fronts = r.frontiers
	m.locked = func(fn func() error) error {
		r.mu.Lock()
		defer r.mu.Unlock()
		return fn()
	}
	m.setAside = r.setAsideErr
	lrs, err := m.st.LogRooms(ctx)
	if err != nil {
		return nil, err
	}
	for _, lr := range lrs {
		rl, err := r.load(ctx, lr)
		var lf *loadFault
		if errors.As(err, &lf) {
			r.quarantine(lr.ID, lr.Label, lf.msg)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("room %s: %w", lr.ID, err)
		}
		if err := m.st.ReplaceMembers(ctx, rl.id, cacheRows(rl.cache)); err != nil {
			return nil, err
		}
		r.rooms[rl.id] = rl
		r.addKeys(rl)
		r.setState(rl.id, &rl.st)
		// A failure does not stop the start: the room's next batch or
		// pull retries it (raiseDue).
		_ = r.raiseWaiting(ctx, rl)
	}
	return r, nil
}

// quarantine sets room aside (Quarantine). The caller holds mu, or is
// opening the rooms.
func (r *Rooms) quarantine(room, label, reason string) {
	// Its reading frontier is not known: reads and Prune hold back what
	// it might have held back.
	r.fmu.Lock()
	r.fronts[room] = readFront{Unknown: true}
	r.fmu.Unlock()
	r.smu.Lock()
	defer r.smu.Unlock()
	if r.quarantined == nil {
		r.quarantined = map[string]Quarantine{}
	}
	r.quarantined[room] = Quarantine{Room: room, Label: label, Reason: reason}
}

// Quarantined lists the rooms set aside, in room id order, each label as
// ShownLabel shows it (read after smu is released: smu is a leaf).
func (r *Rooms) Quarantined() []Quarantine {
	r.smu.Lock()
	out := make([]Quarantine, 0, len(r.quarantined))
	for _, id := range sortedIDs(r.quarantined) {
		out = append(out, r.quarantined[id])
	}
	r.smu.Unlock()
	for i := range out {
		out[i].Label = r.ShownLabel(out[i].Room, out[i].Label)
	}
	return out
}

func (r *Rooms) isQuarantined(room string) bool {
	r.smu.Lock()
	defer r.smu.Unlock()
	_, ok := r.quarantined[room]
	return ok
}
