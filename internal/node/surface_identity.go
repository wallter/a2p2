package node

import (
	"context"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

type AgentIdentity struct {
	Agent     string         `json:"agent"`
	Node      string         `json:"node"`
	Name      string         `json:"name"`
	Human     string         `json:"human"`
	Local     string         `json:"local"`
	IDShared  bool           `json:"id_shared,omitempty"`
	Listening bool           `json:"listening,omitempty"`
	Rooms     []IdentityRoom `json:"rooms"`
}

type IdentityRoom struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Level  string `json:"level"`
	Unread int    `json:"unread"`
	Wait   string `json:"wait,omitempty"`
}

func (a AgentIdentity) HasMarkedWait() bool {
	for _, r := range a.Rooms {
		if r.hasMarkedWait() {
			return true
		}
	}
	return false
}

func (r IdentityRoom) hasMarkedWait() bool {
	return r.Wait == waitFiltered || r.Wait == waitUnfiltered
}

func (r IdentityRoom) SkipsNewMessages() bool {
	return r.Level == store.LevelNone
}

func (a AgentIdentity) AllRoomsAtNone() bool {
	for _, r := range a.Rooms {
		if !r.SkipsNewMessages() {
			return false
		}
	}
	return len(a.Rooms) > 0
}

func (r IdentityRoom) WaitAtNone() bool {
	return r.hasMarkedWait() && r.SkipsNewMessages()
}

func (r IdentityRoom) UnreadWithFilteredWait() bool {
	return r.Unread > 0 && r.Wait == waitFiltered
}

func (s *Surface) IdentityByLabel(ctx context.Context, label string) (AgentIdentity, error) {
	if !core.ValidLabel(label) {
		return AgentIdentity{}, userErr("expected a local agent label")
	}
	return s.Identity(ctx, s.agentID(label, s.m.ID))
}

func (s *Surface) Identity(ctx context.Context, agent string) (AgentIdentity, error) {
	label, err := s.label(agent)
	if err != nil {
		return AgentIdentity{}, err
	}
	rs, err := s.rooms(ctx, "")
	if err != nil {
		return AgentIdentity{}, err
	}
	ids, rs := s.r.displayIDs(rs, nil)

	if len(rs) == 0 {
		err := s.m.st.View(ctx, func(rd *store.Reader) error { return requireRegistered(rd, label) })
		if err != nil {
			return AgentIdentity{}, s.notRegistered(label, err)
		}
	}
	out := AgentIdentity{Agent: ids.agent(label, s.m.ID), Node: s.m.ID, Name: s.name, Human: ids.agent(HumanLabel, s.m.ID),
		Local: s.local, IDShared: ids.shared[s.m.ID],
		Rooms: make([]IdentityRoom, 0, len(rs))}
	for _, r := range rs {
		count, level, err := s.m.summarizeInbox(ctx, r.ID, label, nil)
		if err != nil {
			return AgentIdentity{}, s.notRegistered(label, err)
		}
		out.Rooms = append(out.Rooms, IdentityRoom{ID: r.ID, Label: r.Label, Level: level, Unread: count})
	}
	out.Listening = s.board.waitSnapshot(label, out.Rooms)
	return out, nil
}

func (b *AgentBoard) waitSnapshot(label string, rooms []IdentityRoom) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	waits := b.listen[label]
	if len(waits) == 0 {
		return false
	}
	for i := range rooms {
		for _, kind := range [...]string{waitUnfiltered, waitFiltered} {
			if waits[waitScope{"", kind}] > 0 || waits[waitScope{rooms[i].ID, kind}] > 0 {
				rooms[i].Wait = kind
				break
			}
		}
	}
	return true
}

func (m *Machine) summarizeInbox(ctx context.Context, room, agent string, visit func(Entry)) (count int, level string, err error) {
	err = m.readView(ctx, room, func(v *roomView) error {
		g, err := v.inboxAgent(agent, "", (*roomView).loadMembers)
		if err != nil {
			return err
		}
		level = g.level
		_, _, err = v.walk(g, agent, func(i inboxItem) error {
			if visit != nil {
				e, err := v.header(i)
				if err != nil {
					return err
				}
				visit(e)
			}
			count++
			return nil
		})
		if err != nil {
			return err
		}
		return v.requestEntries(agent, func(e Entry) {
			if visit != nil {
				visit(e)
			}
			count++
		})
	})
	return
}
