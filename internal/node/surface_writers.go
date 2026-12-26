// Who has written in each room, for the lists of whom a message can be sent to.

package node

import (
	"context"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

type WriterView struct {
	Agent string
	Node  string
	Last  time.Time

	Listening bool

	// Inactive is a writer AgentActive leaves out of a list by default.
	Inactive bool
}

const maxWriters = 64

func (s *Surface) writers(ctx context.Context, rooms []RoomInfo, lastUse map[string]time.Time, address func(string, string) string) (map[string][]WriterView, error) {
	now := s.m.now()
	out := map[string][]WriterView{}
	err := s.m.st.View(ctx, func(rd *store.Reader) error {
		for _, r := range rooms {
			nodes := make([]string, 0, len(r.Members))
			for _, m := range r.Members {
				nodes = append(nodes, m.Node)
			}
			ws, err := rd.Writers(r.ID, nodes, maxWriters)
			if err != nil {
				return err
			}
			for _, w := range ws {
				x := WriterView{Agent: address(w.Agent, w.Node), Node: w.Node, Last: w.Last}
				last := w.Last
				if w.Node == s.m.ID {
					x.Listening = s.board.Listening(w.Agent)
					if t := lastUse[w.Agent]; t.After(last) {
						last = t
					}
				}
				x.Inactive = !IsPerson(w.Agent) && !AgentActive(last, x.Listening, now)
				out[r.ID] = append(out[r.ID], x)
			}
		}
		return nil
	})
	return out, err
}

func (s *Surface) RoomWriters(ctx context.Context, rooms []RoomInfo) (map[string][]WriterView, error) {
	var nodes []string
	for _, r := range rooms {
		for _, m := range r.Members {
			nodes = append(nodes, m.Node)
		}
	}
	ids, err := s.ids(ctx, nodes)
	if err != nil {
		return nil, err
	}
	agents, err := s.Agents(ctx)
	if err != nil {
		return nil, err
	}
	return s.writers(ctx, rooms, lastUses(agents), ids.agent)
}

func (s *Surface) PageWriters(ctx context.Context, room string) ([]WriterView, error) {
	id, err := s.ResolveRoom(ctx, room)
	if err != nil {
		return nil, err
	}
	info, err := s.r.roomInfo(id)
	if err != nil {
		return nil, err
	}
	agents, err := s.Agents(ctx)
	if err != nil {
		return nil, err
	}
	writers, err := s.writers(ctx, []RoomInfo{info}, lastUses(agents), func(label, node string) string {
		return label + "@" + node
	})
	if err != nil {
		return nil, err
	}
	// The page's state leaves out the agents not active: this list has them, so
	// that one can be picked by typing its name.
	return s.withHidden(writers[id], agents), nil
}
