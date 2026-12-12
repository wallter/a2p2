package node

import (
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// AgentRecentFor is how long after its last call an agent of this machine
// is still listed by peers and by the text of status (D96). Labels are
// never deleted, so a machine that runs short-lived workers gathers
// hundreds; status --json and the local API still give them all.
const AgentRecentFor = 7 * 24 * time.Hour

// RecentAgents returns the agents seen within AgentRecentFor of now, the
// most recent first and at most limit, and how many of agents it left out.
func RecentAgents(agents []store.Agent, now time.Time, limit int) (recent []store.Agent, omitted int) {
	for _, a := range agents {
		if now.Sub(a.LastSeen) <= AgentRecentFor {
			recent = append(recent, a)
		}
	}
	slices.SortStableFunc(recent, func(a, b store.Agent) int { return b.LastSeen.Compare(a.LastSeen) })
	recent = recent[:min(len(recent), limit)]
	return recent, len(agents) - len(recent)
}
