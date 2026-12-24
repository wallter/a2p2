package node

import (
	"bytes"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/wire"
)

type secretRAM struct {
	mu      sync.Mutex
	entries map[secretKey]*secretEntry
	tombs   map[secretMsg]time.Time
	used    int
}

func newSecretRAM() *secretRAM {
	return &secretRAM{entries: map[secretKey]*secretEntry{}, tombs: map[secretMsg]time.Time{}}
}

func (s *secretRAM) Hold(k secretKey, self string, allowed []string, data []byte, ttl time.Duration, now time.Time) error {
	if len(allowed) > secretMaxRecipients {
		return errSecretRecipients
	}
	if ttl <= 0 {
		ttl = secretDefaultTTL
	}
	return s.add(k, secretAuthor, self, slices.Clone(allowed), data, min(ttl, secretMaxTTL), now)
}

func (s *secretRAM) Admit(k secretKey, author string, data []byte, remaining time.Duration, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(now)
	if e, ok := s.entries[k]; ok {
		if e.author != author {
			return errSecretConflict
		}
		return nil
	}
	if remaining <= 0 {
		return errSecretExpired
	}
	return s.addLocked(k, secretRecipient, author, nil, data, min(remaining, secretMaxTTL), now)
}

func (s *secretRAM) add(k secretKey, role secretRole, author string, allowed []string, data []byte, ttl time.Duration, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(now)
	return s.addLocked(k, role, author, allowed, data, ttl, now)
}

func (s *secretRAM) addLocked(k secretKey, role secretRole, author string, allowed []string, data []byte, ttl time.Duration, now time.Time) error {
	switch {
	case len(data) == 0:
		return errSecretEmpty
	case len(data) > wire.SecretMaxBytes:
		return errSecretTooLarge
	}
	if _, dead := s.tombs[secretMsg{k.Room, k.Msg}]; dead {
		return errSecretRevoked
	}
	switch {
	case len(s.tombs) >= secretMaxTombs:
		return errSecretTombsFull
	case s.entries[k] != nil:
		return errSecretConflict
	case len(s.entries) >= secretMaxEntries:
		return errSecretEntries
	case s.used+len(data) > secretRAMBudget:
		return errSecretBudget
	}
	s.entries[k] = &secretEntry{role: role, author: author, allowed: allowed, data: bytes.Clone(data), expires: now.Add(ttl), held: now}
	s.used += len(data)
	return nil
}

func (s *secretRAM) liveLocked(k secretKey, now time.Time) *secretEntry {
	e := s.entries[k]
	if e == nil {
		return nil
	}
	if !now.Before(e.expires) {
		s.dropLocked(k, e)
		s.tombLocked(k.Room, k.Msg, now)
		return nil
	}
	return e
}

func (s *secretRAM) dropLocked(k secretKey, e *secretEntry) {
	clear(e.data)
	s.used -= len(e.data)
	delete(s.entries, k)
}

func (s *secretRAM) Serve(k secretKey, machine string, now time.Time) ([]byte, time.Duration, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.liveLocked(k, now)
	if e == nil || e.role != secretAuthor || !slices.Contains(e.allowed, machine) {
		return nil, 0, false
	}
	e.log(secretGetServed, machine, now)
	return bytes.Clone(e.data), e.expires.Sub(now), true
}

func (s *secretRAM) Holds(room, msg string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.entries {
		if k.Room == room && k.Msg == msg {
			return true
		}
	}
	return false
}

func (s *secretRAM) Take(k secretKey, now time.Time) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.liveLocked(k, now)
	if e == nil {
		return nil, false
	}
	return bytes.Clone(e.data), true
}

func (s *secretRAM) Mark(k secretKey, kind secretEventKind, machine string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.liveLocked(k, now); e != nil && e.role == secretAuthor {
		e.log(kind, machine, now)
	}
}

func (e *secretEntry) log(kind secretEventKind, machine string, now time.Time) {
	if len(e.events) >= secretMaxEvents {
		e.events = append(e.events[:0], e.events[1:]...)
	}
	e.events = append(e.events, secretEvent{Kind: kind, Machine: machine, At: now})
}

func (s *secretRAM) Invalidate(room, msg string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(now)
	for k, e := range s.entries {
		if k.Room == room && k.Msg == msg {
			s.dropLocked(k, e)
		}
	}
	s.tombLocked(room, msg, now)
}

func (s *secretRAM) InvalidateIfHeld(room, msg string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(now)
	dropped := false
	for k, e := range s.entries {
		if k.Room == room && k.Msg == msg {
			s.dropLocked(k, e)
			dropped = true
		}
	}
	if dropped {
		s.tombLocked(room, msg, now)
	}
}

func (s *secretRAM) DropRoom(room string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(now)
	for k, e := range s.entries {
		if k.Room == room {
			s.dropLocked(k, e)
			s.tombLocked(k.Room, k.Msg, now)
		}
	}
}

func (s *secretRAM) tombLocked(room, msg string, now time.Time) {
	m := secretMsg{room, msg}
	if until := now.Add(secretMaxTTL); until.After(s.tombs[m]) {
		s.tombs[m] = until
	}
}

func (s *secretRAM) Sweep(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(now)
}

func (s *secretRAM) sweepLocked(now time.Time) {
	for k, e := range s.entries {
		if !now.Before(e.expires) {
			s.dropLocked(k, e)
			s.tombLocked(k.Room, k.Msg, now)
		}
	}
	for m, t := range s.tombs {
		if !now.Before(t) {
			delete(s.tombs, m)
		}
	}
}

func (s *secretRAM) List(now time.Time) []secretInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(now)
	out := make([]secretInfo, 0, len(s.entries))
	for k, e := range s.entries {
		out = append(out, secretInfo{Key: k, Role: e.role, Author: e.author, Allowed: slices.Clone(e.allowed),
			Expires: e.expires, Held: e.held, Events: slices.Clone(e.events)})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].Key, out[j].Key
		return a.Room+"\x00"+a.Msg+"\x00"+a.ID < b.Room+"\x00"+b.Msg+"\x00"+b.ID
	})
	return out
}

func (s *secretRAM) Withdrawn(room, msg string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(now)
	_, dead := s.tombs[secretMsg{room, msg}]
	return dead
}
