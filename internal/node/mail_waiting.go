package node

import (
	"context"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// roster is what lists of agents need to know about the agents of this machine,
// by label: each one's last use of a2p2 and, for those that are not active,
// whether mail is waiting for it.
type roster struct {
	last    map[string]time.Time
	waiting map[string]bool
}

func lastUses(agents []store.Agent) roster {
	out := roster{last: make(map[string]time.Time, len(agents))}
	for _, a := range agents {
		out.last[a.Label] = agentLatest(a)
	}
	return out
}

// roster reads it for the given agents. Mail is waiting for an agent that is
// not active when a message of one of the rooms, not withdrawn, names it and
// was written after its last use of a2p2: it cannot have read it.
func (s *Surface) roster(ctx context.Context, agents []store.Agent, rooms []RoomInfo) (roster, error) {
	out := lastUses(agents)
	out.waiting = map[string]bool{}
	now := s.m.now()
	idle := map[string]time.Time{}
	var since time.Time
	for _, a := range agents {
		last := out.last[a.Label]
		if IsPerson(a.Label) || AgentActive(last, s.board.Listening(a.Label), now) {
			continue
		}
		idle[a.Label] = last
		if since.IsZero() || last.Before(since) {
			since = last
		}
	}
	if len(idle) == 0 {
		return out, nil
	}
	// Older text is gone, so there is nothing further back to wait for it.
	if oldest := now.Add(-store.Retention); since.Before(oldest) {
		since = oldest
	}
	for _, r := range rooms {
		// Those found waiting in an earlier room are not looked for again.
		var seek []string
		for label := range idle {
			if !out.waiting[label] {
				seek = append(seek, label)
			}
		}
		if len(seek) == 0 {
			break
		}
		err := s.m.viewWith(ctx, r.ID, (*roomView).loadForEntries, func(v *roomView) error {
			return v.markWaiting(s.m.ID, seek, since, idle, out.waiting)
		})
		if err != nil {
			return roster{}, err
		}
	}
	return out, nil
}

// markWaiting marks each of these agents that a message of the room, written
// after its last use of a2p2 and still shown, names.
func (v *roomView) markWaiting(node string, agents []string, since time.Time, lastUse map[string]time.Time, waiting map[string]bool) error {
	var named []*rec
	err := v.rd.ReadNaming(v.room, agents, since, func(h store.ReadRecord, referenced bool) {
		if !v.hidden(h.Author) {
			named = append(named, v.cacheMessage(h, referenced))
		}
	})
	if err != nil {
		return err
	}
	for _, h := range named {
		isNews := func(to core.Addressee) bool {
			last, ok := lastUse[to.Agent]
			return ok && to.Node == node && !waiting[to.Agent] && h.f.Created.After(last)
		}
		if !slices.ContainsFunc(h.f.To, isNews) {
			continue
		}
		item, err := v.threadItem(h)
		if err != nil {
			return err
		}
		if item.kind != EntryMessage {
			continue
		}
		for _, to := range h.f.To {
			if isNews(to) {
				waiting[to.Agent] = true
			}
		}
	}
	return nil
}
