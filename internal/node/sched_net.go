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
		{&o.NetSignalFloor, NetSignalFloor}, {&o.NetResetFloor, NetResetFloor}, {&o.WakeSlack, WakeSlack},
	} {
		if *d.v <= 0 {
			*d.v = d.d
		}
	}
	return o
}

func (s *Scheduler) NetChanged(string) {
	s.x.ResetTransport()
	s.release(func(string) bool { return true })
	s.wakeSleepers()
}

func (s *Scheduler) PeerContact(peer string) {
	if s.release(func(p string) bool { return p == peer }) {
		s.wakeSleepers()
	}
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

func (s *Scheduler) release(match func(peer string) bool) bool {
	now := s.o.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	any := false
	for k, ps := range s.peers {
		if !ps.transport || !now.Before(ps.until) || !match(k[1]) || now.Sub(ps.resetAt) < s.o.NetResetFloor {
			continue
		}
		ps.fails = min(ps.fails, 1)
		ps.until = now.Add(time.Duration(s.o.Jitter() * float64(SchedBackoffMin)))
		ps.resetAt = now
		ps.transport = false
		any = true
	}
	return any
}
