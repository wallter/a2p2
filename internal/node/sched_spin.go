package node

import "time"

// changed ends the spin back-offs of a room once it has changed since the
// exchange that spun: there may be something to send. It leaves
// SchedBackoffMin after the spin, so that a peer that answers every wait at
// once and keeps changing the room gets about one exchange a second. The count
// of spins stays, and so do back-offs after a failure or a refusal.
func (s *Scheduler) changed(room string, seq uint64) {
	now := s.o.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, ps := range s.peers {
		if k[0] != room || ps.fails > 0 || ps.spins == 0 || seq <= ps.seq || !s.active(ps, now) {
			continue
		}
		ps.seq = seq
		spun := ps.until.Add(-ps.span)
		if d := spun.Add(SchedBackoffMin).Sub(now); d <= 0 {
			ps.until = time.Time{}
		} else if d < ps.until.Sub(now) {
			s.setUntil(ps, now, d)
		}
	}
}
