package node

// What a room gives out: its entries as a member passes them on, its
// resolved membership, and the publications that count them.

import (
	"github.com/wallter/a2p2/internal/members"
)

// Offer returns the room's entries as a member passes them on: accepted
// entries in causal order, then held and refused ones (fork evidence) in
// arrival order, as wire objects. Invalid entries are never passed on.
func (r *Rooms) Offer(room string) ([][]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[room]
	if rl == nil {
		return nil, ErrNoRoom
	}
	var out [][]byte
	for _, v := range rl.mach.Offer() {
		out = append(out, v.Wire())
	}
	return out, nil
}

// State returns the room's resolved membership. Open fork evidence is not
// part of it: until a removal settles a fork, the branch accepted first
// stands here [M11], and the evidence counts only as a removal vote [M12].
//
// It reads the copy kept under smu, never waiting for mu, so that it may
// be called with the store's file lock held (a gate's prepare) [K4].
func (r *Rooms) State(room string) (members.State, error) {
	r.smu.Lock()
	defer r.smu.Unlock()
	st, ok := r.states[room]
	if !ok {
		return members.State{}, ErrNoRoom
	}
	return st, nil
}

// setState records room's membership for State; st nil drops it. The
// caller holds mu, or is opening the rooms.
func (r *Rooms) setState(room string, st *members.State) {
	r.smu.Lock()
	defer r.smu.Unlock()
	if r.states == nil {
		r.states = map[string]members.State{}
	}
	if st == nil {
		delete(r.states, room)
	} else {
		r.states[room] = *st
	}
	r.current = currentMembers(r.states, r.m.ID)
	r.stateVer.Add(1)
}

// publication is one room's count of membership publications (pubs).
type publication struct {
	n    int64
	wait chan struct{} // closed when the one in progress ends; nil if none
}

// beginPublish marks a commit that may change room's membership as in
// progress; the returned end, called once its state is published (or
// restored), ends it. The caller holds mu.
func (r *Rooms) beginPublish(room string) (end func()) {
	r.smu.Lock()
	if r.pubs == nil {
		r.pubs = map[string]*publication{}
	}
	p := r.pubs[room]
	if p == nil {
		p = &publication{}
		r.pubs[room] = p
	}
	p.n++
	p.wait = make(chan struct{})
	r.smu.Unlock()
	return func() {
		r.smu.Lock()
		defer r.smu.Unlock()
		p.n++
		close(p.wait)
		p.wait = nil
	}
}

// stateAt is State with the count of room's publications it was read at.
// While a publication is in progress it returns only wait, closed when it
// ends: the state then may be older than what the store has committed.
func (r *Rooms) stateAt(room string) (st members.State, n int64, wait <-chan struct{}, err error) {
	r.smu.Lock()
	defer r.smu.Unlock()
	if p := r.pubs[room]; p != nil {
		if p.wait != nil {
			return members.State{}, p.n, p.wait, nil
		}
		n = p.n
	}
	st, ok := r.states[room]
	if !ok {
		return members.State{}, n, nil, ErrNoRoom
	}
	return st, n, nil, nil
}

// published is the count of room's publications begun or ended.
func (r *Rooms) published(room string) int64 {
	r.smu.Lock()
	defer r.smu.Unlock()
	if p := r.pubs[room]; p != nil {
		return p.n
	}
	return 0
}

func (r *Rooms) room(room string) (*roomLog, error) {
	rl := r.rooms[room]
	if rl == nil {
		return nil, ErrNoRoom
	}
	return rl, nil
}
