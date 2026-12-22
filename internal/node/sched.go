package node

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"
)

const (
	SchedWait       = 60 * time.Second
	SchedProbe      = 10 * time.Second
	SchedBackoffMin = time.Second
	SchedBackoffMax = 5 * time.Minute
)

type SchedOpts struct {
	Now    func() time.Time
	After  func(time.Duration) <-chan time.Time
	Jitter func() float64
	Wait   time.Duration
	Probe  time.Duration

	NetPoll        time.Duration
	NetSettle      time.Duration
	NetSignalFloor time.Duration
	NetResetFloor  time.Duration
	ContactSilence time.Duration
	WakeSlack      time.Duration
}

type Scheduler struct {
	x *Exchange
	o SchedOpts

	mu      sync.Mutex
	poke    chan struct{}
	gen     int
	peers   map[[2]string]*peerState
	contact map[string]time.Time
	resets  map[string]resetRec
	rooms   map[string]*roomSched

	beforeLook func()
	beforePull func(room string, slot int)
	loopDone   func(room string)
}

type peerState struct {
	fails int
	ok    int
	until time.Time
	offer int
	spins int
	seq   uint64 // the room's change counter before the last spin

	transport bool
	span      time.Duration
	pending   bool
	resetGen  int
}

type roomSched struct {
	cur [2]string
	rot int
}

const (
	slotStable = iota
	slotRotating
)

func NewScheduler(x *Exchange, o SchedOpts) *Scheduler {
	o = o.Filled()
	return &Scheduler{x: x, o: o, poke: make(chan struct{}), peers: map[[2]string]*peerState{}, contact: map[string]time.Time{}, resets: map[string]resetRec{}, rooms: map[string]*roomSched{}}
}

func (s *Scheduler) Run(ctx context.Context) {
	type loop struct {
		gen  int64
		stop context.CancelFunc
		done chan struct{}
	}
	loops := map[string]*loop{}
	defer func() {
		for _, l := range loops {
			l.stop()
		}
		for _, l := range loops {
			<-l.done
		}
	}()
	for {
		wake := s.x.r.m.wakes.wait(roomSet)
		if s.beforeLook != nil {
			s.beforeLook()
		}
		held := s.held()
		s.prune(s.x.r.OtherMembers())
		for room, l := range loops {
			if g, ok := held[room]; !ok || g != l.gen {
				l.stop()
				<-l.done
				delete(loops, room)
			}
		}
		for room, gen := range held {
			if l := loops[room]; l != nil {
				select {
				case <-l.done:
					delete(loops, room)
				default:
					continue
				}
			}
			rctx, stop := context.WithCancel(ctx)
			l := &loop{gen: gen, stop: stop, done: make(chan struct{})}
			loops[room] = l
			go func() {
				defer close(l.done)
				s.room(rctx, room, gen)
			}()
		}
		s.x.keepBook()
		s.x.tidy(ctx)
		select {
		case <-wake:
		case <-s.o.After(tidyEvery):
		case <-ctx.Done():
			return
		}
	}
}

func (s *Scheduler) held() map[string]int64 {
	r := s.x.r
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]int64, len(r.rooms))
	for id, rl := range r.rooms {
		out[id] = rl.gen
	}
	return out
}

func (s *Scheduler) room(ctx context.Context, room string, gen int64) {
	s.start(ctx, room, gen)
	var wg sync.WaitGroup
	for _, slot := range []int{slotStable, slotRotating} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.anchor(ctx, room, gen, slot)
		}()
	}
	wg.Wait()
	s.mu.Lock()
	delete(s.rooms, room)
	for k := range s.peers {
		if k[0] == room {
			delete(s.peers, k)
		}
	}
	s.mu.Unlock()
	if s.loopDone != nil {
		s.loopDone(room)
	}
}

func (s *Scheduler) start(ctx context.Context, room string, gen int64) {
	done := 0
	tried := map[string]bool{}
	for done < 2 && ctx.Err() == nil {
		if g, err := s.x.r.Gen(room); err != nil || g != gen {
			return
		}
		var peer string
		for _, p := range s.eligible(room) {
			if !tried[p] {
				peer = p
				break
			}
		}
		if peer == "" {
			return
		}
		tried[peer] = true
		g := s.generation()
		if _, err := s.x.Pull(ctx, room, peer, PullOpts{headsFirst: true, Offer: true, OfferLimit: s.offerOf(room, peer)}); err != nil {
			s.failedAt(room, peer, err, g)
			continue
		}
		s.succeeded(room, peer)
		done++
	}
}

func (s *Scheduler) anchor(ctx context.Context, room string, gen int64, slot int) {

	var offered uint64
	first, probed, again := true, false, false
	cur := ""
	for ctx.Err() == nil {

		wake, seq := s.x.r.m.wakes.sub(room)
		poked := s.pokes()
		if g, err := s.x.r.Gen(room); err != nil || g != gen {
			return
		}
		s.changed(room, seq)
		peer, idle := s.pick(room, slot)
		if peer == "" {
			s.sleep(ctx, wake, poked, idle)
			continue
		}
		if s.beforePull != nil {
			s.beforePull(room, slot)
		}
		if peer != cur {
			cur, probed = peer, slot == slotStable
		}
		wait := s.o.Wait
		if !probed {
			wait = s.o.Probe
		}
		if again {
			wait = 0
		}
		again = false
		offer := first || seq != offered
		began := s.o.Now()
		g := s.generation()
		st, err := s.x.Pull(ctx, room, peer, PullOpts{headsFirst: true, Offer: offer, OfferLimit: s.offerOf(room, peer),
			WaitMS: wait.Milliseconds(), Stop: wake})
		switch {
		case ctx.Err() != nil:
			return
		case err == nil && st.Capped && (st.Stored+st.Repaired+st.Entries > 0 || st.Offered > 0):

			s.succeeded(room, peer)
			s.spun(room, peer, false, seq)
			again = true
		case err == nil && st.Capped:

			s.succeeded(room, peer)
			s.spun(room, peer, true, seq)
		case err == nil:
			if offer && !st.Capped {
				first, offered = false, seq
			}
			s.succeeded(room, peer)

			stored := st.Stored+st.Repaired+st.Entries > 0
			early := s.o.Now().Sub(began) < wait/2
			spun := !stored && (st.Same == 0 || early)
			gave := offer && st.Offered+st.Given > 0
			// An answer that came early for a file it wants is no spin, but
			// does not end the count either.
			if stored || !gave && !(spun && s.x.files != nil && s.x.files.newWork(ctx, room, peer, st.wants)) {
				s.spun(room, peer, spun, seq)
			}
			if slot == slotRotating {
				if probed {
					s.rotate(room)
				}
				probed = true
			}
		case errors.Is(err, ErrWaitStopped):
			if slot == slotRotating {
				s.rotate(room)
			}
		case errors.Is(err, ErrStaleGeneration), errors.Is(err, ErrNoRoom), errors.Is(err, ErrPeerNotMember):

		default:
			s.failedAt(room, peer, err, g)
			if slot == slotRotating {
				s.rotate(room)
			}
		}
	}
}

func (s *Scheduler) sleep(ctx context.Context, wake, poked <-chan struct{}, d time.Duration) {
	select {
	case <-s.o.After(d):
	case <-wake:
	case <-poked:
	case <-ctx.Done():
	}
}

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
		if p != s.x.r.m.ID && b.canDial(p) {
			some = true
			break
		}
	}
	if !some {
		return in
	}
	var out []string
	for _, p := range in {
		if b.canDial(p) {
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

func (s *Scheduler) failed(room, peer string, err error) {
	s.failedAt(room, peer, err, -1)
}

func (s *Scheduler) failedAt(room, peer string, err error, gen int) {
	now := s.o.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if gen < 0 {
		gen = s.gen
	}
	ps := s.state(room, peer)
	var pe *PullError
	errors.As(err, &pe)
	switch {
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
