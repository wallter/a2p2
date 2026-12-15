package node

import (
	"context"

	"github.com/wallter/a2p2/internal/store"
)

// AgentIdentity is the part of status and unread mail needed at the start
// of a session. It excludes other agents, sender lists and message text.
type AgentIdentity struct {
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
}

// Identity reads one room at a time without issuing receipts. A room
// set aside still participates in label disambiguation but is not listed.
func (s *Surface) Identity(ctx context.Context, agent string) (AgentIdentity, error) {
	label, err := s.label(agent)
	if err != nil {
		return AgentIdentity{}, err
	}
	rs, err := s.rooms(ctx)
	if err != nil {
		return AgentIdentity{}, err
	}
	ids, rs, err := s.idsIn(rs, nil)
	if err != nil {
		return AgentIdentity{}, err
	}
	// Inbox checks registration in each room. Even the local room
	// can be set aside, leaving no inbox to perform that check.
	if len(rs) == 0 {
		err := s.m.st.View(ctx, func(rd *store.Reader) error { return requireRegistered(rd, label) })
		if err != nil {
			return AgentIdentity{}, s.notRegistered(label, err)
		}
	}
	out := AgentIdentity{Node: s.m.ID, Name: s.name, Human: ids.agent(HumanLabel, s.m.ID),
		Local: s.local, IDShared: ids.shared[s.m.ID], Listening: s.Listening(label),
		Rooms: make([]IdentityRoom, 0, len(rs))}
	for _, r := range rs {
		v, err := s.m.Inbox(ctx, r.ID, label)
		if err != nil {
			return AgentIdentity{}, s.notRegistered(label, err)
		}
		out.Rooms = append(out.Rooms, IdentityRoom{ID: r.ID, Label: r.Label, Level: v.levels[r.ID], Unread: len(v.Entries)})
	}
	return out, nil
}
