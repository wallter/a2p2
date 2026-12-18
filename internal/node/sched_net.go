package node

import (
	"math/rand/v2"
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
	for _, ps := range s.peers {
		if ps.transport && s.active(ps, now) {
			s.resetOrDefer(ps, now)
		}
	}
	s.mu.Unlock()
	s.wakeSleepers()
}

func (s *Scheduler) PeerContact(peer string) {
	now := s.o.Now()
	s.mu.Lock()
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

func (s *Scheduler) generation() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gen
}

func (s *Scheduler) resetOrDefer(ps *peerState, now time.Time) {
	if now.Sub(ps.resetAt) >= s.o.NetResetFloor {
		s.reset(ps, now)
	} else {
		ps.pending = true
	}
}

func (s *Scheduler) nudge() time.Duration {
	return time.Duration(s.o.Jitter() * float64(SchedBackoffMin))
}

func (s *Scheduler) reset(ps *peerState, now time.Time) {
	ps.fails = min(ps.fails, 1)
	s.setUntil(ps, now, s.nudge())
	ps.resetAt, ps.transport, ps.pending = now, false, false
}

func (s *Scheduler) applyPending(now time.Time) {
	for _, ps := range s.peers {
		switch {
		case !ps.pending:
		case !ps.transport || !s.active(ps, now):
			ps.pending = false
		case now.Sub(ps.resetAt) >= s.o.NetResetFloor:
			s.reset(ps, now)
		}
	}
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
