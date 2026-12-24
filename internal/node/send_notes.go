package node

import (
	"context"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// noteRecipients adds what a written message owes its sender about the
// recipients it went to.
func (s *Surface) noteRecipients(ctx context.Context, sent *Sent) {
	sent.NotRegistered = s.unregisteredHere(ctx, sent.To)
	sent.NotSeen = s.notSeenThere(ctx, sent.Room, sent.To)
	sent.Quiet = s.quietMachines(ctx, sent.Room, sent.To)
}

// IdleAfter is how long an agent of this machine goes without using a2p2
// before a send to it says so. Nothing is refused for it.
const IdleAfter = 3 * 24 * time.Hour

// IdleAgent is an addressee on this machine that has been idle for IdleAfter.
type IdleAgent struct {
	To         core.Addressee
	LastActive time.Time
	Days       int
}

// IdleHere reports the agents among to that live here and have not used a2p2
// for IdleAfter. One that is waiting for mail, or never registered, is not idle.
func (s *Surface) IdleHere(ctx context.Context, to []core.Addressee) []IdleAgent {
	var out []IdleAgent
	now := s.m.now()
	for _, a := range to {
		if a.Node != s.m.ID || IsPerson(a.Agent) || s.board.Listening(a.Agent) {
			continue
		}
		ag, found, err := s.m.st.AgentByID(ctx, s.agentID(a.Agent, a.Node))
		if err != nil || !found {
			continue
		}
		last := agentLatest(ag)
		if idle := now.Sub(last); !AgentActive(last, false, now) {
			out = append(out, IdleAgent{To: a, LastActive: last, Days: int(idle / (24 * time.Hour))})
		}
	}
	return out
}

func (s *Surface) unregisteredHere(ctx context.Context, to []core.Addressee) []core.Addressee {
	var out []core.Addressee
	_ = s.m.st.View(ctx, func(rd *store.Reader) error {
		for _, a := range to {
			if a.Node != s.m.ID {
				continue
			}
			ok, err := rd.Registered(a.Agent)
			if err != nil {
				out = nil
				return err
			}
			if !ok {
				out = append(out, a)
			}
		}
		return nil
	})
	return out
}

func (s *Surface) quietMachines(ctx context.Context, room string, to []core.Addressee) []QuietMachine {
	var nodes []string
	for _, a := range to {
		if a.Node != s.m.ID && !slices.Contains(nodes, a.Node) {
			nodes = append(nodes, a.Node)
		}
	}
	st, err := s.r.State(room)
	if err != nil {
		return nil
	}
	nodes = slices.DeleteFunc(nodes, func(n string) bool { return !slices.Contains(st.Members, n) })
	if len(nodes) == 0 {
		return nil
	}
	var out []QuietMachine
	now := s.m.now()
	_ = s.m.st.View(ctx, func(rd *store.Reader) error {
		heard, err := rd.LastHeard(nodes...)
		if err != nil {
			return err
		}
		for _, n := range nodes {
			if at := heard[n]; now.Sub(at) > QuietAfter {
				out = append(out, QuietMachine{Node: n, LastHeard: at})
			}
		}
		return nil
	})
	return out
}

func (s *Surface) labelled(ctx context.Context, sent Sent) Sent {
	sent.Label, _ = s.roomLabel(ctx, sent.Room)
	if st, err := s.r.State(sent.Room); err == nil {
		sent.OnlyMachine = sent.State == RequestSent && !slices.ContainsFunc(st.Members, func(n string) bool { return n != s.m.ID })
	}
	return sent
}
