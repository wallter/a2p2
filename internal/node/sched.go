package node

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

const (
	SchedWait       = 60 * time.Second
	SchedProbe      = 10 * time.Second
	SchedBackoffMin = time.Second
	SchedBackoffMax = 5 * time.Minute
	SchedStoreRetry = 10 * time.Second // while this machine's disk fails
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
	for done < 2 && ctx.Err() == nil && !s.cannotStore(ctx) {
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

// cannotStore: what a pull brought would be lost.
func (s *Scheduler) cannotStore(ctx context.Context) bool {
	f := s.x.r.m.st.TryWrite(ctx, false)
	return f != nil && f.Kind != store.FaultDamaged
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
		if s.cannotStore(ctx) {
			s.sleep(ctx, nil, poked, SchedStoreRetry)
			continue
		}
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
