package node

import (
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// MaxPeerAgents bounds the local roster returned for peers.
const MaxPeerAgents = 25

// AgentRecentFor is how long after its latest sign of life an agent of
// this machine is still listed by peers and by the text of status (D96).
// Labels are never deleted, so a machine that runs short-lived workers
// gathers hundreds; status --json and the local API still give them all.
const AgentRecentFor = 7 * 24 * time.Hour

// agentLatest is the later of when the agent last registered and when it
// last was active. LastSeen stands alone for old rows and for activity the
// store throttled (D77), which leave LastActive zero or behind.
func agentLatest(a store.Agent) time.Time {
	if a.LastActive.After(a.LastSeen) {
		return a.LastActive
	}
	return a.LastSeen
}

// RecentAgents returns the agents whose later of last seen and last active
// is within AgentRecentFor of now, the most recent first and at most limit,
// and how many of agents it left out.
func RecentAgents(agents []store.Agent, now time.Time, limit int) (recent []store.Agent, omitted int) {
	for _, a := range agents {
		if now.Sub(agentLatest(a)) <= AgentRecentFor {
			recent = append(recent, a)
		}
	}
	slices.SortStableFunc(recent, func(a, b store.Agent) int { return agentLatest(b).Compare(agentLatest(a)) })
	recent = recent[:min(len(recent), limit)]
	return recent, len(agents) - len(recent)
}
