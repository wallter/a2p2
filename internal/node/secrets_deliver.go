package node

import (
	"context"
	"errors"
	"slices"
	"sort"
	"sync"
	"time"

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
