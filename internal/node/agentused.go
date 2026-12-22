package node

import (
	"context"
	"time"
)

// Whether an agent uses a2p2 outlives the daemon without a column of its own:
// a registration sets last_active_at to last_seen_at or leaves it older, so a
// last_active_at after last_seen_at is a call the agent made in its own name.
// That call, or a registration after one, writes it where the once-a-minute
// rule of MarkActive would not.

// UsesA2P2 reports whether the agent made a request in its own name since the
// daemon started or, by what is stored, less than IdleAfter ago. Registering,
// as a2p2 mcp does in every session, is none.
func (s *Surface) UsesA2P2(ctx context.Context, label string) bool {
	if s.board.isUser(label) {
		return true
	}
	a, found, err := s.m.st.AgentByID(ctx, s.agentID(label, s.m.ID))
	if err != nil || !found || !a.LastActive.After(a.LastSeen) || !AgentActive(a.LastActive, false, s.m.now()) {
		return false
	}
	s.board.used(label) // so that a new registration keeps it
	return true
}

// noteUse has the drain store that the agent uses a2p2.
func (s *Surface) noteUse(id string) {
	a := &s.act
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return
	}
	if a.uses == nil {
		a.uses = map[string]bool{}
	}
	if len(a.uses) < maxActiveMarks {
		a.uses[id] = true
	}
	s.startDrain()
}

func (s *Surface) storeUse(base context.Context, id string) {
	ctx, cancel := context.WithTimeout(base, time.Second)
	defer cancel()
	a, found, err := s.m.st.AgentByID(ctx, id)
	if err != nil || !found || a.LastActive.After(a.LastSeen) {
		return
	}
	at := s.m.now()
	if after := a.LastSeen.Add(time.Millisecond); at.Before(after) {
		at = after // stored in milliseconds
	}
	_ = s.m.st.MarkActive(ctx, id, at, 0)
}
