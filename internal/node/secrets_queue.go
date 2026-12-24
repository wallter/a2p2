package node

import (
	"time"

	"github.com/wallter/a2p2/internal/store"
)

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
