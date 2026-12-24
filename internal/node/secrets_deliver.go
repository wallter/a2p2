package node

import (
	"context"
	"errors"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

const (
	SecretsInterval = 15 * time.Second

	secretPutBackoffMin = 5 * time.Second
	secretPutBackoffMax = 2 * time.Minute
	secretGetBackoffMin = 10 * time.Second
	secretGetBackoffMax = 10 * time.Minute

	secretFetchMaxNotHeld = 3

	secretTransfersAtOnce = 4
	secretAbsentGrace     = time.Minute
	secretRepushEvery     = 5 * time.Minute
	secretMaxPending      = 1024
)

type secretJob struct {
	key  secretKey
	peer string
	get  bool
}

type secretTry struct {
	tries     int
	notHeld   int
	notBefore time.Time
	done      bool
	acked     bool
}

type Secrets struct {
	m *Machine
	r *Rooms
	t wire.SecretTransport

	base context.Context
	stop context.CancelFunc
	wg   sync.WaitGroup
	kick chan struct{}
	slot chan struct{}

	mu       sync.Mutex
	dirty    map[string]bool
	pending  map[secretKey]pendingFetch
	finished map[secretKey]time.Time
	up       chan struct{}
	upOnce   sync.Once
	busy     map[secretJob]bool
	tries    map[secretJob]secretTry
}

type pendingFetch struct {
	author  string
	created time.Time
}

var errSecretNotLive = errors.New("secret: the carrying message is not live here")

func NewSecrets(r *Rooms, t wire.SecretTransport) *Secrets {
	s := &Secrets{m: r.m, r: r, t: t, kick: make(chan struct{}, 1), dirty: map[string]bool{},
		slot: make(chan struct{}, secretTransfersAtOnce), pending: map[secretKey]pendingFetch{}, finished: map[secretKey]time.Time{}, up: make(chan struct{}),
		busy: map[secretJob]bool{}, tries: map[secretJob]secretTry{}}
	s.base, s.stop = context.WithCancel(context.Background())
	r.m.secretWake = s.Soon
	r.m.secretFound = s.found
	return s
}

func (s *Secrets) Soon(room string) {
	s.mu.Lock()
	s.dirty[room] = true
	s.mu.Unlock()
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

func (s *Secrets) Pump(ctx context.Context) {
	s.mu.Lock()
	rooms := make([]string, 0, len(s.dirty))
	for r := range s.dirty {
		rooms = append(rooms, r)
	}
	clear(s.dirty)
	s.mu.Unlock()
	sort.Strings(rooms)
	for _, room := range rooms {
		s.tickRoom(ctx, room)
	}
}

func (s *Secrets) Started() <-chan struct{} { return s.up }

func (s *Secrets) Close() {
	s.mu.Lock()
	s.stop()
	s.mu.Unlock()
	s.wg.Wait()
}

func (s *Secrets) Wait() { s.wg.Wait() }

func (s *Secrets) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	s.discoverAll(ctx)
	s.Tick(ctx)
	s.upOnce.Do(func() { close(s.up) })
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Tick(ctx)
		case <-s.kick:
			s.Pump(ctx)
		}
	}
}

func (s *Secrets) discoverAll(ctx context.Context) {
	if s.m.secrets == nil || s.t == nil {
		return
	}
	since := s.m.now().Add(-secretMaxTTL)
	for _, room := range s.roomIDs() {
		var cs []store.SecretCarrier
		err := s.m.st.View(ctx, func(rd *store.Reader) (err error) {
			cs, err = rd.SecretCarriers(room, since)
			return err
		})
		if err == nil {
			s.add(room, cs)
		}
	}
}

func (s *Secrets) roomIDs() []string {
	s.r.mu.Lock()
	rooms := make([]string, 0, len(s.r.rooms))
	for id := range s.r.rooms {
		rooms = append(rooms, id)
	}
	s.r.mu.Unlock()
	sort.Strings(rooms)
	return rooms
}

func (s *Secrets) Tick(ctx context.Context) {
	if s.m.secrets == nil {
		return
	}
	now := s.m.now()
	s.m.secrets.Sweep(now)
	rooms := s.roomIDs()
	for _, e := range s.m.secrets.List(now) {
		if !slices.Contains(rooms, e.Key.Room) {
			s.m.secrets.Invalidate(e.Key.Room, e.Key.Msg, now)
		}
	}
	s.mu.Lock()
	for k := range s.pending {
		if !slices.Contains(rooms, k.Room) {
			delete(s.pending, k)
		}
	}
	for k, until := range s.finished {
		if !slices.Contains(rooms, k.Room) || !now.Before(until) {
			delete(s.finished, k)
		}
	}
	for j := range s.tries {
		if !slices.Contains(rooms, j.key.Room) {
			delete(s.tries, j)
		}
	}
	s.mu.Unlock()
	for _, room := range rooms {
		s.tickRoom(ctx, room)
	}
}

func (s *Secrets) found(room string, cs []store.SecretCarrier) {
	s.add(room, cs)
	s.Soon(room)
}

func (s *Secrets) add(room string, cs []store.SecretCarrier) {
	if s.m.secrets == nil || s.t == nil {
		return
	}
	now := s.m.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range cs {
		k := secretKey{Room: room, Msg: c.Msg, ID: c.ID}
		if !now.Before(c.Created.Add(secretMaxTTL)) || c.Author == s.m.ID {
			continue
		}
		if _, done := s.finished[k]; done {
			continue
		}
		if _, ok := s.pending[k]; ok {
			s.retryNowLocked(k)
			continue
		}
		if s.m.secrets.Holds(room, c.Msg) || s.m.secrets.Withdrawn(room, c.Msg, now) {
			continue
		}
		s.pending[k] = pendingFetch{author: c.Author, created: c.Created}
	}
	s.capPendingLocked()
}

func (s *Secrets) capPendingLocked() {
	for len(s.pending) > secretMaxPending {
		var oldest secretKey
		var at time.Time
		first := true
		for k, p := range s.pending {
			if first || p.created.Before(at) || p.created.Equal(at) && k.Msg+k.ID < oldest.Msg+oldest.ID {
				oldest, at, first = k, p.created, false
			}
		}
		delete(s.pending, oldest)
		for jj := range s.tries {
			if jj.key == oldest && jj.get && !s.busy[jj] {
				delete(s.tries, jj)
			}
		}
	}
}

func (s *Secrets) retryNowLocked(key secretKey) {
	for j := range s.tries {
		if j.key == key && j.get && !s.busy[j] {
			delete(s.tries, j)
		}
	}
}

func (s *Secrets) retire(key secretKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.retireLocked(key)
}

func (s *Secrets) drop(key secretKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pending, key)
	for j := range s.tries {
		if j.key == key && j.get {
			delete(s.tries, j)
		}
	}
}

func (s *Secrets) retireLocked(key secretKey) {
	created := s.m.now()
	if p, ok := s.pending[key]; ok {
		created = p.created
	}
	delete(s.pending, key)
	for j := range s.tries {
		if j.key == key && j.get {
			delete(s.tries, j)
		}
	}
	s.finished[key] = created.Add(secretMaxTTL)
	for len(s.finished) > secretMaxPending {
		var oldest secretKey
		var at time.Time
		first := true
		for k, u := range s.finished {
			if first || u.Before(at) {
				oldest, at, first = k, u, false
			}
		}
		delete(s.finished, oldest)
	}
}

func (s *Secrets) tickRoom(ctx context.Context, room string) {
	if s.m.secrets == nil {
		return
	}
	wanted := map[secretJob]bool{}
	s.pushHeld(ctx, room, wanted)
	s.fetchCarried(ctx, room)
	s.mu.Lock()
	for j := range s.tries {
		if j.key.Room != room || s.busy[j] {
			continue
		}
		if _, ok := s.pending[j.key]; j.get && !ok || !j.get && !wanted[j] {
			delete(s.tries, j)
		}
	}
	s.mu.Unlock()
}

func (s *Secrets) pushHeld(ctx context.Context, room string, wanted map[secretJob]bool) {
	now := s.m.now()
	for _, e := range s.m.secrets.List(now) {
		if e.Key.Room != room {
			continue
		}
		vd, err := s.r.checkSecret(ctx, room, e.Key.Msg, e.Key.ID)
		if err != nil {
			for _, p := range e.Allowed {
				wanted[secretJob{key: e.Key, peer: p}] = true
			}
			continue
		}
		if vd.state == carrierAbsent && e.Role == secretAuthor && now.Before(e.Held.Add(secretAbsentGrace)) {
			for _, p := range e.Allowed {
				wanted[secretJob{key: e.Key, peer: p}] = true
			}
			continue
		}
		if vd.state != carrierLive {
			s.m.secrets.Invalidate(room, e.Key.Msg, now)
			continue
		}
		if e.Role != secretAuthor || s.t == nil {
			continue
		}
		for _, p := range e.Allowed {
			job := secretJob{key: e.Key, peer: p}
			wanted[job] = true
			if p != s.m.ID && slices.Contains(vd.members, p) {
				s.launch(job, func(ctx context.Context) { s.put(ctx, job, e.Expires) })
			}
		}
	}
}

func (s *Secrets) fetchCarried(ctx context.Context, room string) {
	if s.t == nil {
		return
	}
	now := s.m.now()
	s.mu.Lock()
	keys := make([]secretKey, 0, len(s.pending))
	for k := range s.pending {
		if k.Room == room {
			keys = append(keys, k)
		}
	}
	s.mu.Unlock()
	sort.Slice(keys, func(i, j int) bool { return keys[i].Msg+keys[i].ID < keys[j].Msg+keys[j].ID })
	for _, key := range keys {
		s.mu.Lock()
		p := s.pending[key]
		s.mu.Unlock()
		if !now.Before(p.created.Add(secretMaxTTL)) {
			s.mu.Lock()
			delete(s.pending, key)
			s.mu.Unlock()
			continue
		}
		if s.m.secrets.Holds(room, key.Msg) || s.m.secrets.Withdrawn(room, key.Msg, now) {
			s.retire(key)
			continue
		}
		vd, err := s.r.checkSecret(ctx, room, key.Msg, key.ID)
		if err != nil {
			continue
		}
		if vd.state == carrierDead {
			s.drop(key)
			continue
		}
		job := secretJob{key: key, peer: p.author, get: true}
		if !s.ready(job, now) {
			continue
		}
		if vd.state != carrierLive || !slices.Contains(vd.members, p.author) {
			s.finish(job, errSecretNotLive, false)
			continue
		}
		s.launch(job, func(ctx context.Context) { s.get(ctx, job) })
	}
}

func (s *Secrets) ready(j secretJob, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.tries[j]
	return !s.busy[j] && !now.Before(st.notBefore)
}

func (s *Secrets) launch(j secretJob, fn func(context.Context)) {
	s.mu.Lock()
	st := s.tries[j]
	if _, live := s.pending[j.key]; j.get && !live {
		s.mu.Unlock()
		return
	}
	if s.busy[j] || st.done || s.m.now().Before(st.notBefore) || s.base.Err() != nil {
		s.mu.Unlock()
		return
	}
	select {
	case s.slot <- struct{}{}:
	default:
		s.mu.Unlock()
		return
	}
	s.busy[j] = true
	s.wg.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		defer func() {
			s.mu.Lock()
			delete(s.busy, j)
			s.mu.Unlock()
			<-s.slot
			s.Soon(j.key.Room)
		}()
		fn(s.base)
	}()
}

func (s *Secrets) put(ctx context.Context, j secretJob, expires time.Time) {
	_ = s.m.hookAt("secrets:dispatch")
	vd, err := s.r.checkSecret(ctx, j.key.Room, j.key.Msg, j.key.ID)
	if err != nil || vd.state != carrierLive || !slices.Contains(vd.members, j.peer) {
		s.finish(j, errSecretNotLive, false)
		return
	}
	now := s.m.now()
	data, ok := s.m.secrets.Take(j.key, now)
	if !ok {
		return
	}
	defer clear(data)
	s.mu.Lock()
	first := s.tries[j].tries == 0 && !s.tries[j].acked
	s.mu.Unlock()
	if first {
		s.m.secrets.Mark(j.key, secretPutAttempted, j.peer, now)
	}
	err = s.t.PutSecret(ctx, j.peer, j.key.Room, j.key.Msg, j.key.ID, data, expires.Sub(now))
	if err == nil {
		s.mu.Lock()
		seen := s.tries[j].acked
		s.mu.Unlock()
		if !seen {
			s.m.secrets.Mark(j.key, secretPutAcked, j.peer, s.m.now())
		}
	}
	s.finish(j, err, errors.Is(err, wire.ErrSecretNotMember))
}

func (s *Secrets) get(ctx context.Context, j secretJob) {
	_ = s.m.hookAt("secrets:dispatch")
	vd0, err0 := s.r.checkSecret(ctx, j.key.Room, j.key.Msg, j.key.ID)
	if err0 == nil && vd0.state == carrierDead {
		s.drop(j.key)
		return
	}
	if err0 != nil || vd0.state != carrierLive || !slices.Contains(vd0.members, j.peer) {
		s.finish(j, errSecretNotLive, false)
		return
	}
	data, remaining, err := s.t.GetSecret(ctx, j.peer, j.key.Room, j.key.Msg, j.key.ID)
	if err == nil {
		vd, cerr := s.r.checkSecret(ctx, j.key.Room, j.key.Msg, j.key.ID)
		if cerr != nil || vd.state != carrierLive || !slices.Contains(vd.members, j.peer) {
			clear(data)
			if cerr == nil && vd.state == carrierDead {
				s.drop(j.key)
				return
			}
			s.finish(j, errSecretNotLive, false)
			return
		}
		err = s.m.secrets.Admit(j.key, j.peer, data, remaining, s.m.now())
		clear(data)
		if vd, cerr := s.r.checkSecret(ctx, j.key.Room, j.key.Msg, j.key.ID); cerr == nil && vd.state != carrierLive {
			s.m.secrets.Invalidate(j.key.Room, j.key.Msg, s.m.now())
		}
	}
	s.finish(j, err, err == nil)
}

func (s *Secrets) finish(j secretJob, err error, done bool) {
	lo, hi := secretPutBackoffMin, secretPutBackoffMax
	if j.get {
		lo, hi = secretGetBackoffMin, secretGetBackoffMax
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.tries[j]
	st.tries++
	switch {
	case err == nil && !j.get:
		st.tries = 0
		st.acked = true
		st.notBefore = s.m.now().Add(secretRepushEvery)
	case err == nil || done:
		st.done = true
		if j.get {
			s.retireLocked(j.key)
			return
		}
	default:
		if j.get && errors.Is(err, wire.ErrSecretNotHeld) {
			st.notHeld++
		} else {
			st.notHeld = 0
		}
		if j.get && st.notHeld >= secretFetchMaxNotHeld {
			s.retireLocked(j.key)
			return
		}
		d := secretBackoff(st.tries, lo, hi)
		var re *wire.SecretRetryError
		if errors.As(err, &re) {
			d = max(d, min(re.After, core.HolderDelayMax))
		}
		st.notBefore = s.m.now().Add(d)
	}
	s.tries[j] = st
}

func secretBackoff(tries int, lo, hi time.Duration) time.Duration {
	d := lo
	for i := 1; i < tries && d < hi; i++ {
		d *= 2
	}
	return min(d, hi)
}
