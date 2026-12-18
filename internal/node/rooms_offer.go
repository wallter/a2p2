package node

import (
	"github.com/wallter/a2p2/internal/members"
)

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

func (r *Rooms) State(room string) (members.State, error) {
	r.smu.Lock()
	defer r.smu.Unlock()
	st, ok := r.states[room]
	if !ok {
		return members.State{}, ErrNoRoom
	}
	return st, nil
}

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
	r.idCacheReady = false
	r.idCache = nil
	r.stateVer.Add(1)
}

type publication struct {
	n    int64
	wait chan struct{}
}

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
