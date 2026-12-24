package node

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

const MaxPeerAgents = 25

// agentLatest is the agent's own last call, or its registration if it made none.
// IdleAfter is how long an agent of this machine goes without using a2p2
// before it no longer counts as active.
const IdleAfter = 3 * 24 * time.Hour

func agentLatest(a store.Agent) time.Time {
	if !a.LastActive.IsZero() {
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

// ShortList is what status and the page list: ActiveAgents without a limit, the
// levels without those of the agents left out, and how many those are.
func ShortList(agents []store.Agent, levels []store.AgentLevel, now time.Time) ([]store.Agent, []store.AgentLevel, int) {
	shown, others := ActiveAgents(agents, now, len(agents))
	hidden := map[string]bool{}
	for _, a := range agents {
		hidden[a.ID] = true
	}
	for _, a := range shown {
		delete(hidden, a.ID)
	}
	kept := slices.DeleteFunc(slices.Clone(levels), func(l store.AgentLevel) bool { return hidden[l.Agent] })
	return append([]store.Agent{}, shown...), kept, others
}

// PageAgents is the list of agents that the page shows: the short one, without
// their folders. omitted counts the others.
func (s *Surface) PageAgents(ctx context.Context) (agents []store.Agent, omitted int, err error) {
	if agents, err = s.Agents(ctx); err != nil {
		return nil, 0, err
	}
	for i := range agents {
		agents[i].Listening = s.board.Listening(agents[i].Label)
		agents[i].Cwd = ""
	}
	agents, _, omitted = ShortList(agents, nil, s.m.now())
	return agents, omitted, nil
}

// withHidden adds to writers the agents of this machine that are not active and
// not among them.
func (s *Surface) withHidden(writers []WriterView, agents []store.Agent) []WriterView {
	now := s.m.now()
	for _, a := range agents {
		address, last := a.Label+"@"+s.m.ID, agentLatest(a)
		if !IsPerson(a.Label) && !AgentActive(last, s.board.Listening(a.Label), now) &&
			!slices.ContainsFunc(writers, func(w WriterView) bool { return w.Agent == address }) {
			writers = append(writers, WriterView{Agent: address, Node: s.m.ID, Last: last, Inactive: true})
		}
	}
	return writers
}

// latestAgents returns the limit agents that used a2p2 last, without their
// directories, which other agents are not told.
func latestAgents(agents []store.Agent, limit int) []store.Agent {
	out := slices.Clone(agents)
	slices.SortStableFunc(out, func(a, b store.Agent) int {
		return cmp.Or(agentLatest(b).Compare(agentLatest(a)), b.LastSeen.Compare(a.LastSeen), cmp.Compare(a.ID, b.ID))
	})
	out = out[:min(len(out), limit)]
	for i := range out {
		out[i].Cwd = ""
	}
	return out
}
