package node

import "context"

// UsesA2P2 reports whether the agent made a call in its own name less than
// IdleAfter ago. A registration, as a2p2 mcp makes in every session, is none,
// nor is a call of the wake hook. The memory knows a call that is not stored
// yet; the store outlives the daemon.
func (s *Surface) UsesA2P2(ctx context.Context, label string) bool {
	now := s.m.now()
	id := s.agentID(label, s.m.ID)
	if AgentActive(s.act.calledAt(id), false, now) {
		return true
	}
	a, found, err := s.m.st.AgentByID(ctx, id)
	// Equal times are a registration by an older version (store.touchAgent).
	return err == nil && found && !a.LastActive.Equal(a.LastSeen) && AgentActive(a.LastActive, false, now)
}
