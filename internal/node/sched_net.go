package node

import (
	"math/rand/v2"
	"slices"
	"time"
)

const (
	NetPoll        = 5 * time.Second
	NetSettle      = 2 * time.Second
	NetSignalFloor = 10 * time.Second
	NetResetFloor  = 30 * time.Second
	WakeSlack      = 15 * time.Second
	ContactSilence = SchedBackoffMax
)

func (o SchedOpts) Filled() SchedOpts {
	if o.Now == nil {
		o.Now = time.Now
	}
	now := o.Now
	o.Now = func() time.Time { return now().Round(0) }
	if o.After == nil {
		o.After = time.After
	}
	if o.Jitter == nil {
		o.Jitter = rand.Float64
	}
	for _, d := range []struct {
		v *time.Duration
		d time.Duration
	}{
		{&o.Wait, SchedWait}, {&o.Probe, SchedProbe}, {&o.NetPoll, NetPoll}, {&o.NetSettle, NetSettle},
		{&o.NetSignalFloor, NetSignalFloor}, {&o.NetResetFloor, NetResetFloor}, {&o.ContactSilence, ContactSilence}, {&o.WakeSlack, WakeSlack},
	} {
		if *d.v <= 0 {
			*d.v = d.d
		}
	}
	return o
}

func (s *Scheduler) NetChanged(string) {
	s.x.ResetTransport()
	s.mu.Lock()
	now := s.o.Now()
	s.gen++
	fresh := map[string]bool{}
	for k, ps := range s.peers {
		if ps.transport && s.active(ps, now) {
			s.resetOrDefer(k[1], ps, now, fresh)
		}
	}
	s.stamp(fresh, now)
	s.mu.Unlock()
	s.wakeSleepers()
}

func (s *Scheduler) PeerContact(peer string) {
	now := s.o.Now()
	s.mu.Lock()
	s.sweep(now)
	prev, seen := s.contact[peer]
	s.contact[peer] = now
	if d := now.Sub(prev); seen && d >= 0 && d < s.o.ContactSilence {
		s.mu.Unlock()
		return
	}
	any := false
	for k, ps := range s.peers {
		if k[1] == peer && ps.transport && s.active(ps, now) {
			s.setUntil(ps, now, s.nudge())
			ps.transport = false
			any = true
		}
	}
	s.mu.Unlock()
	if any {
		s.wakeSleepers()
	}
}

// PeerReached is PeerContact for an address of the peer that answered this
// machine because somebody asked: it is pulled now, however recent its last contact.
func (s *Scheduler) PeerReached(peer string) {
	s.mu.Lock()
	delete(s.contact, peer)
	s.mu.Unlock()
	s.PeerContact(peer)
}

func (s *Scheduler) generation() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gen
}

type resetRec struct {
	at  time.Time
	gen int
}

func (s *Scheduler) floorOK(peer string, now time.Time) bool {
	return elapsed(s.resets[peer].at, now, s.o.NetResetFloor)
}

func elapsed(since, now time.Time, d time.Duration) bool {
	e := now.Sub(since)
	return e < 0 || e >= d
}

func (s *Scheduler) resetOrDefer(peer string, ps *peerState, now time.Time, fresh map[string]bool) {
	if fresh[peer] || s.floorOK(peer, now) {
		s.reset(ps, now)
		fresh[peer] = true
	} else {
		ps.pending = true
	}
}

func (s *Scheduler) stamp(fresh map[string]bool, now time.Time) {
	for p := range fresh {
		s.resets[p] = resetRec{at: now, gen: s.gen}
	}
}

func (s *Scheduler) sweep(now time.Time) {
	for p, t := range s.contact {
		if elapsed(t, now, s.o.ContactSilence) {
			delete(s.contact, p)
		}
	}
	for p, r := range s.resets {
		if elapsed(r.at, now, s.o.NetResetFloor) {
			delete(s.resets, p)
		}
	}
}

func (s *Scheduler) prune(members []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for p := range s.contact {
		if !slices.Contains(members, p) {
			delete(s.contact, p)
		}
	}
	for p := range s.resets {
		if !slices.Contains(members, p) {
			delete(s.resets, p)
		}
	}
}

func (s *Scheduler) nudge() time.Duration {
	return time.Duration(s.o.Jitter() * float64(SchedBackoffMin))
}

func (s *Scheduler) reset(ps *peerState, now time.Time) {
	ps.fails = min(ps.fails, 1)
	s.setUntil(ps, now, s.nudge())
	ps.transport, ps.pending, ps.resetGen = false, false, s.gen+1
}

func (s *Scheduler) applyPending(now time.Time) {
	s.sweep(now)
	fresh := map[string]bool{}
	for k, ps := range s.peers {
		switch {
		case !ps.pending:
		case !ps.transport || !s.active(ps, now):
			ps.pending = false
		case fresh[k[1]] || s.floorOK(k[1], now):
			s.reset(ps, now)
			fresh[k[1]] = true
		}
	}
	s.stamp(fresh, now)
}

func (s *Scheduler) active(ps *peerState, now time.Time) bool {
	return now.Before(ps.until) && ps.until.Sub(now) <= ps.span+s.o.WakeSlack
}

func (s *Scheduler) setUntil(ps *peerState, now time.Time, d time.Duration) {
	ps.until, ps.span = now.Add(d), d
}

func (s *Scheduler) pokes() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.poke
}

func (s *Scheduler) wakeSleepers() {
	s.mu.Lock()
	defer s.mu.Unlock()
	close(s.poke)
	s.poke = make(chan struct{})
}
