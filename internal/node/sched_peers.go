package node

import (
	"errors"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func (s *Scheduler) eligible(room string) []string {
	members, heads := s.roomNow(room)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.eligibleLocked(room, members, heads)
}

func (s *Scheduler) roomNow(room string) (members, heads []string) {
	r := s.x.r
	r.mu.Lock()
	defer r.mu.Unlock()
	if rl := r.rooms[room]; rl != nil {
		members = slices.Clone(rl.st.Members)
		heads, _ = rl.logHeads()
	}
	return members, heads
}

func (s *Scheduler) eligibleLocked(room string, members, heads []string) []string {
	r := s.x.r
	now := s.o.Now()
	s.applyPending(now)
	var out []string
	for _, p := range members {
		if p == r.m.ID {
			continue
		}
		if s.x.muted(room, p, heads) {
			continue
		}
		if ps := s.peers[[2]string{room, p}]; ps != nil && s.active(ps, now) {
			continue
		}
		out = append(out, p)
	}
	slices.SortStableFunc(out, func(a, b string) int {
		pa, pb := s.peers[[2]string{room, a}], s.peers[[2]string{room, b}]
		fa, fb, oa, ob := 0, 0, 0, 0
		if pa != nil {
			fa, oa = pa.fails, pa.ok
		}
		if pb != nil {
			fb, ob = pb.fails, pb.ok
		}
		switch {
		case fa != fb:
			return fa - fb
		case oa != ob:
			return ob - oa
		}
		return compareStr(a, b)
	})
	return s.dialable(out, members)
}

func (s *Scheduler) dialable(in, members []string) []string {
	b := s.x.book
	if b == nil {
		return in
	}
	some := false
	for _, p := range members {
		if p != s.x.r.m.ID && b.CanDial(p) {
			some = true
			break
		}
	}
	if !some {
		return in
	}
	var out []string
	for _, p := range in {
		if b.CanDial(p) {
			out = append(out, p)
		}
	}
	return out
}

func (s *Scheduler) pick(room string, slot int) (string, time.Duration) {
	members, heads := s.roomNow(room)
	s.mu.Lock()
	defer s.mu.Unlock()

	el := s.eligibleLocked(room, members, heads)
	rs := s.rooms[room]
	if rs == nil {
		rs = &roomSched{}
		s.rooms[room] = rs
	}
	var peer string
	switch slot {
	case slotStable:

		for _, p := range el {
			if p != rs.cur[slotRotating] {
				peer = p
				break
			}
		}
	default:
		var rot []string
		for _, p := range el {
			if p != rs.cur[slotStable] {
				rot = append(rot, p)
			}
		}
		slices.Sort(rot)
		if len(rot) > 0 {
			peer = rot[rs.rot%len(rot)]
		}
	}
	rs.cur[slot] = peer
	if peer != "" {
		return peer, 0
	}

	idle := s.o.Wait
	now := s.o.Now()
	for k, ps := range s.peers {
		if k[0] != room {
			continue
		}
		if s.active(ps, now) && ps.until.Sub(now) < idle {
			idle = ps.until.Sub(now)
		}
		if due := s.resets[k[1]].at.Add(s.o.NetResetFloor).Sub(now); ps.pending && due > 0 && due <= s.o.NetResetFloor && due < idle {
			idle = due
		}
	}
	return "", idle
}

func (s *Scheduler) rotate(room string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rs := s.rooms[room]; rs != nil {
		rs.rot++
	}
}

func (s *Scheduler) state(room, peer string) *peerState {
	k := [2]string{room, peer}
	ps := s.peers[k]
	if ps == nil {
		ps = &peerState{}
		s.peers[k] = ps
	}
	return ps
}

func (s *Scheduler) offerOf(room, peer string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ps := s.peers[[2]string{room, peer}]; ps != nil {
		return ps.offer
	}
	return 0
}

func (s *Scheduler) spun(room, peer string, spun bool, seq uint64) {
	now := s.o.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	ps := s.state(room, peer)
	if !spun {
		ps.spins = 0
		return
	}
	ps.spins++
	ps.seq = seq
	ps.transport = false
	s.setUntil(ps, now, s.backoff(ps.spins))
}

func (s *Scheduler) succeeded(room, peer string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ps := s.state(room, peer)
	ps.fails, ps.until, ps.transport, ps.pending = 0, time.Time{}, false, false
	ps.ok++
}

func (s *Scheduler) failedAt(room, peer string, err error, gen int) {
	now := s.o.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if gen < 0 {
		gen = s.gen
	}
	ps := s.state(room, peer)
	var pe *wire.PullError
	errors.As(err, &pe)
	switch {
	case errors.As(err, new(*store.Fault)): // not the peer's
		s.setUntil(ps, now, SchedStoreRetry)
		return
	case pe != nil && pe.Status == 403:

		ps.fails++
		ps.transport = false
		return
	case pe != nil && pe.Status == 413 && ps.offer != 1:
		if ps.offer == 0 {
			ps.offer = s.x.offerLimit
		}
		ps.offer = max(1, ps.offer/2)
		ps.transport = false
		return
	case pe != nil && (pe.Status == 429 || pe.Status == 503):
		ps.fails++
		s.setUntil(ps, now, max(pe.RetryAfter, SchedBackoffMin))
		ps.transport = false
		return
	}
	ps.fails++
	ps.transport = TransportFailure(err)
	s.setUntil(ps, now, s.backoff(ps.fails))
	if ps.transport && gen < s.gen {
		if rec, ok := s.resets[peer]; ok && rec.gen == s.gen && ps.resetGen != s.gen+1 {
			s.reset(ps, now)
		} else {
			fresh := map[string]bool{}
			s.resetOrDefer(peer, ps, now, fresh)
			s.stamp(fresh, now)
		}
	}
}

func (s *Scheduler) backoff(fails int) time.Duration {
	d := SchedBackoffMin
	for i := 1; i < fails && d < SchedBackoffMax; i++ {
		d *= 2
	}
	d = min(d, SchedBackoffMax)
	return time.Duration(float64(d) * (0.8 + 0.4*s.o.Jitter()))
}
