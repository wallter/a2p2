package node

import (
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

const MaxPeerAgents = 25

const AgentRecentFor = 7 * 24 * time.Hour

func agentLatest(a store.Agent) time.Time {
	if a.LastActive.After(a.LastSeen) {
		return a.LastActive
	}
	return a.LastSeen
}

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
