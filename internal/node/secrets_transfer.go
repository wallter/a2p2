package node

import (
	"context"
	"errors"
	"slices"
	"sort"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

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
