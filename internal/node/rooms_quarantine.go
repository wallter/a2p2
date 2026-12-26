package node

import (
	"context"
	"errors"
	"fmt"
)

type Quarantine struct {
	Room, Label string
	Reason      string
}

const QuarantineText = "set aside: its stored log does not load in this version of a2p2. " +
	"It is not served or pulled, nothing can be sent to it or marked seen in it, and setting it aside deleted nothing"

func QuarantineFix(id string, local bool) string {
	if local {
		return "run the a2p2 version that stored it; the local room cannot be left"
	}
	return "run the a2p2 version that stored it, or a2p2 room leave " + id + " to delete it here and join it again"
}

func (r *Rooms) setAsideErr(room string) error {
	if !r.isQuarantined(room) {
		return nil
	}
	return codedErr(ErrorNotAllowed, "the room is %s; nothing was changed (a2p2 doctor says what to do)", QuarantineText)
}

type loadFault struct{ msg string }

func (e *loadFault) Error() string { return e.msg }

func faultf(format string, a ...any) error { return &loadFault{fmt.Sprintf(format, a...)} }

func OpenRooms(ctx context.Context, m *Machine) (*Rooms, error) {
	r := &Rooms{m: m, rooms: map[string]*roomLog{}, fronts: map[string]readFront{}}
	m.fronts = r.frontiers
	m.rooms = r
	m.locked = func(fn func() error) error {
		r.mu.Lock()
		defer r.mu.Unlock()
		return fn()
	}
	m.setAside = r.setAsideErr
	if err := m.clock.load(ctx, m.st); err != nil {
		return nil, err
	}
	if err := r.admins.load(ctx, m); err != nil {
		return nil, err
	}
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
		if err := m.st.ReplaceMembers(ctx, rl.id, cacheRows(rl.cache), m.now()); err != nil {
			return nil, err
		}
		r.rooms[rl.id] = rl
		r.setState(rl.id, &rl.st)

		_ = r.raiseWaiting(ctx, rl)
	}
	return r, nil
}

func (r *Rooms) quarantine(room, label, reason string) {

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
