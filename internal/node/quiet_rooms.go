// Which rooms a short list leaves out, by one rule for status, whoami and
// peers. A room is quiet if nothing happened in it for IdleAfter, nobody who is
// listed waits for it by name or reads it at a level of its own, and it holds no
// mail for the reader. The local room never is. A quiet room works as before.
package node

import (
	"context"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// quietRooms answers for the rooms ids and the agents labels, mail aside.
func (s *Surface) quietRooms(ctx context.Context, ids, labels []string) (map[string]bool, error) {
	wrote, err := s.m.st.RoomActivity(ctx)
	if err != nil {
		return nil, err
	}
	levels, err := s.m.st.Levels(ctx)
	if err != nil {
		return nil, err
	}
	own := roomsWithOwnLevel(levels, labels)
	waited := s.board.waitedRooms(labels)
	changed, now := s.r.lastChanges(), s.m.now()
	out := map[string]bool{}
	for _, id := range ids {
		recent := now.Sub(time.UnixMilli(wrote[id])) < IdleAfter || now.Sub(changed[id]) < IdleAfter
		if id != s.local && !recent && !own[id] && !waited[id] {
			out[id] = true
		}
	}
	return out, nil
}

// roomsWithOwnLevel names the rooms one of labels has a level of its own in:
// the store keeps a room's row only where it differs from the agent's default.
func roomsWithOwnLevel(levels []store.AgentLevel, labels []string) map[string]bool {
	out := map[string]bool{}
	for _, l := range levels {
		if l.Room != store.DefaultLevelRoom && slices.Contains(labels, l.Agent) {
			out[l.Room] = true
		}
	}
	return out
}

// waitedRooms are the rooms a wait of one of labels names. A wait for every
// room names none.
func (b *AgentBoard) waitedRooms(labels []string) map[string]bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := map[string]bool{}
	for _, label := range labels {
		for _, l := range b.open[label] {
			for _, room := range l.scope.rooms {
				out[room] = true
			}
		}
	}
	return out
}

// lastChanges is when each room's membership last changed, by the signer's
// clock: a room made or joined lately is not quiet before anybody writes.
func (r *Rooms) lastChanges() map[string]time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]time.Time, len(r.rooms))
	for id, rl := range r.rooms {
		for _, e := range rl.ents {
			if at := e.Fields().Created; at.After(out[id]) {
				out[id] = at
			}
		}
	}
	return out
}

// quietStatus marks the quiet rooms of a status: those of the machine's listed
// agents, unless something there waits for the person or is wrong, or holds
// unread mail of the agent caller, if one asks.
func (s *Surface) quietStatus(ctx context.Context, rooms []RoomInfo, agents []store.Agent, forks map[string]int, caller string) error {
	reader, err := s.label(caller)
	if err != nil {
		reader = HumanLabel // no agent of this machine asks
	}
	listed, _ := ActiveAgents(agents, s.m.now(), len(agents))
	labels, ids := make([]string, 0, len(listed)), make([]string, 0, len(rooms))
	for _, a := range listed {
		labels = append(labels, a.Label)
	}
	for _, r := range rooms {
		ids = append(ids, r.ID)
	}
	quiet, err := s.quietRooms(ctx, ids, labels)
	if err != nil {
		return err
	}
	for i := range rooms {
		r := &rooms[i]
		if !quiet[r.ID] || len(r.Requests) > 0 || len(r.Pending) > 0 || r.MayBeRemoved || forks[r.ID] > 0 {
			continue
		}
		// An error is that the reader has no mail here to count yet. The person
		// keeps a room for mail to them, an agent for any unread.
		mail, _, err := s.m.summarizeInbox(ctx, r.ID, reader, nil, nil, nil)
		r.Quiet = err != nil || mail.toYou == 0 && (reader == HumanLabel || mail.unread == 0)
	}
	return nil
}
