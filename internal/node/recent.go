package node

import (
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

const MaxPeerAgents = 25

func agentLatest(a store.Agent) time.Time {
	if a.LastActive.After(a.LastSeen) {
		return a.LastActive
	}
	return a.LastSeen
}

// lastUses gives each agent's latest use of a2p2 on this machine, by label.
func lastUses(agents []store.Agent) map[string]time.Time {
	out := make(map[string]time.Time, len(agents))
	for _, a := range agents {
		out[a.Label] = agentLatest(a)
	}
	return out
}

// AgentActive is the one rule for which agents a list shows by default: a wait
// is open for it, or it used a2p2 (an agent of this machine) or wrote in the
// room (any other) less than IdleAfter before now. An agent that is not active
// stays addressable; only lists leave it out.
func AgentActive(last time.Time, listening bool, now time.Time) bool {
	return listening || now.Sub(last) < IdleAfter
}

// ActiveAgents returns the active agents, those an open wait listens for first
// and then the most recent, at most limit of them, with the person added if
// that leaves them out, and how many agents are left out.
func ActiveAgents(agents []store.Agent, now time.Time, limit int) (active []store.Agent, omitted int) {
	var person []store.Agent
	for _, a := range agents {
		switch {
		case IsPerson(a.Label):
			person = append(person, a)
		case AgentActive(agentLatest(a), a.Listening, now):
			active = append(active, a)
		}
	}
	// An agent that listens is never cut for one that only called lately.
	order := func(a, b store.Agent) int {
		switch {
		case a.Listening == b.Listening:
			return agentLatest(b).Compare(agentLatest(a))
		case a.Listening:
			return -1
		}
		return 1
	}
	slices.SortStableFunc(active, order)
	active = append(active[:min(len(active), limit)], person...)
	slices.SortStableFunc(active, order)
	return active, len(agents) - len(active)
}
