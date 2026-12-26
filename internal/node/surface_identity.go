package node

import (
	"context"
	"strconv"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

type AgentIdentity struct {
	Agent      string         `json:"agent"`
	Node       string         `json:"node"`
	Name       string         `json:"name"`
	Human      string         `json:"human"`
	Local      string         `json:"local"`
	IDShared   bool           `json:"id_shared,omitempty"`
	Listening  bool           `json:"listening,omitempty"`
	Listener   *Listener      `json:"listener,omitempty"`
	LastActive string         `json:"last_active,omitempty"`
	Rooms      []IdentityRoom `json:"rooms"`
	Unanswered string         `json:"unanswered,omitempty"` // what it asked and got nothing back for
}

type IdentityRoom struct {
	ID           string `json:"id"`
	Label        string `json:"label"`
	Level        string `json:"level"`
	Unread       int    `json:"unread"`
	ToYou        int    `json:"to_you,omitempty"` // how many of them are for the agent itself
	Quiet        bool   `json:"quiet,omitempty"`  // a short list leaves it out (quiet_rooms.go)
	Wait         string `json:"wait,omitempty"`
	OldestUnread string `json:"oldest_unread,omitempty"`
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
	shown := s.shownLabels(rs)

	if len(rs) == 0 {
		err := s.m.st.View(ctx, func(rd *store.Reader) error { return requireRegistered(rd, label) })
		if err != nil {
			return AgentIdentity{}, s.notRegistered(label, err)
		}
	}
	out := AgentIdentity{Agent: ids.agent(label, s.m.ID), Node: s.m.ID, Name: s.name, Human: ids.agent(HumanLabel, s.m.ID),
		Local: s.local, IDShared: ids.shared[s.m.ID],
		Rooms: make([]IdentityRoom, 0, len(rs))}
	a, found, err := s.m.st.AgentByID(ctx, s.agentID(label, s.m.ID))
	if err != nil {
		return AgentIdentity{}, err
	}
	if found && !a.LastActive.IsZero() {
		out.LastActive = a.LastActive.UTC().Format(timeFormat)
	}
	roomIDs := idsOf(rs)
	quiet, err := s.quietRooms(ctx, roomIDs, []string{label})
	if err != nil {
		return AgentIdentity{}, err
	}
	out.Unanswered = s.unanswered(ctx, label, roomIDs)
	silent, err := s.m.silentRooms(ctx, label, roomIDs)
	if err != nil {
		return AgentIdentity{}, err
	}
	for _, r := range rs {
		var oldest time.Time
		var n inboxCount
		level, ok := silent[r.ID]
		if !ok {
			if n, level, err = s.m.summarizeInbox(ctx, r.ID, label, nil, nil, &oldest); err != nil {
				return AgentIdentity{}, s.notRegistered(label, err)
			}
		}
		room := IdentityRoom{ID: r.ID, Label: shown[r.ID], Level: level, Unread: n.unread, ToYou: n.toYou, Quiet: quiet[r.ID] && n.unread == 0}
		if n.unread > 0 && !oldest.IsZero() {
			room.OldestUnread = oldest.UTC().Format(timeFormat)
		}
		out.Rooms = append(out.Rooms, room)
	}
	out.Listening, out.Listener = s.board.waitSnapshot(label, out.Rooms)
	return out, nil
}

// SplitUnread is the unread count of a room as a status line shows it, with
// ToYouWords. It is empty for a room at level none, which counts no new mail,
// unless a notice of mail shown before is unread there.
func (r IdentityRoom) SplitUnread() string {
	switch {
	case r.Unread > 0:
		return strconv.Itoa(r.Unread) + " unread (" + ToYouWords(r.Unread, r.ToYou) + ")"
	case r.SkipsNewMessages():
		return ""
	}
	return "0 unread"
}

type inboxCount struct{ unread, toYou int }

// summarizeInbox counts the unread mail of one room: with a look, only what the
// look takes and would wake for.
func (m *Machine) summarizeInbox(ctx context.Context, room, agent string, look *waitLook, visit func(Entry), oldest *time.Time) (n inboxCount, level string, err error) {
	oldestAt := time.Time{}
	keep := func(t time.Time) {
		if oldest == nil || t.IsZero() || (!oldestAt.IsZero() && !t.Before(oldestAt)) {
			return
		}
		oldestAt = t
	}
	err = m.readView(ctx, room, func(v *roomView) error {
		g, err := v.inboxAgent(agent, "", (*roomView).loadForEntries)
		if err != nil {
			return err
		}
		level = g.level
		_, _, err = v.walk(g, agent, func(i inboxItem) error {
			if look != nil {
				e, err := v.header(i)
				if err != nil {
					return err
				}
				e.ToYou = e.addressedTo(v.self, agent)
				look.wakes = false
				if ok, err := look.take(v, g, agent, e); err != nil || !ok || !look.wakes {
					return err
				}
			}
			keep(i.h.f.Created)
			mine, err := v.itemFor(i, agent)
			if err != nil {
				return err
			}
			if mine {
				n.toYou++
			}
			if visit != nil {
				e, err := v.header(i)
				if err != nil {
					return err
				}
				visit(e)
			}
			n.unread++
			return nil
		})
		if err != nil {
			return err
		}
		return v.requestEntries(agent, func(e Entry) {
			keep(e.Created)
			if visit != nil {
				visit(e)
			}
			n.unread++
			n.toYou++
		})
	})
	if oldest != nil {
		*oldest = oldestAt
	}
	return
}
