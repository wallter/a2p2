package node

import (
	"context"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// AgentIdentity is the part of status and unread mail needed at the start
// of a session. It excludes other agents, sender lists and message text.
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

// IdentityRoom pairs the count with the level used to compute it.
type IdentityRoom struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Level  string `json:"level"`
	Unread int    `json:"unread"`
	Wait   string `json:"wait,omitempty"`
}

// HasMarkedWait distinguishes room-specific evidence from listening alone.
// Ordinary inbox waits and older daemons can omit all room scopes.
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

// SkipsNewMessages depends on the subscription, even before a wait
// starts. Already listed mail can still be unread.
func (r IdentityRoom) SkipsNewMessages() bool {
	return r.Level == store.LevelNone
}

// AllRoomsAtNone requires positive evidence for every room.
func (a AgentIdentity) AllRoomsAtNone() bool {
	for _, r := range a.Rooms {
		if !r.SkipsNewMessages() {
			return false
		}
	}
	return len(a.Rooms) > 0
}

// WaitAtNone reports a marked wait in a room that skips new mail.
func (r IdentityRoom) WaitAtNone() bool {
	return r.hasMarkedWait() && r.SkipsNewMessages()
}

// UnreadWithFilteredWait flags a possible mismatch, without inferring
// which messages matched or whether an adapter delivered a prompt.
func (r IdentityRoom) UnreadWithFilteredWait() bool {
	return r.Unread > 0 && r.Wait == waitFiltered
}

// IdentityByLabel inspects an exact label without registering it (D125).
func (s *Surface) IdentityByLabel(ctx context.Context, label string) (AgentIdentity, error) {
	if !core.ValidLabel(label) {
		return AgentIdentity{}, userErr("expected a local agent label")
	}
	return s.Identity(ctx, s.agentID(label, s.m.ID))
}

// Identity reads one room at a time without issuing receipts. A room
// set aside still participates in label disambiguation but is not listed.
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
	// Inbox checks registration in each room. Even the local room
	// can be set aside, leaving no inbox to perform that check.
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

// waitSnapshot takes listening and room scopes under the same lock.
// A wider wait covers the room even if a narrower one is also open.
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

// summarizeInbox counts the same entries as a full listing. A hook
// also collects headers, while identity needs only the count and level.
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
