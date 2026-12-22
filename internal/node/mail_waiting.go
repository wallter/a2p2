package node

import (
	"context"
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

const waitingBatch = 200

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
		err := s.m.viewWith(ctx, r.ID, (*roomView).loadForEntries, func(v *roomView) error {
			return v.addressedSince(since, func(to core.Addressee, at time.Time) {
				if last, ok := idle[to.Agent]; ok && to.Node == s.m.ID && at.After(last) {
					out.waiting[to.Agent] = true
				}
			})
		})
		if err != nil {
			return roster{}, err
		}
	}
	return out, nil
}

// addressedSince visits every addressee of the room's messages written after
// since that are still shown, newest first.
func (v *roomView) addressedSince(since time.Time, visit func(core.Addressee, time.Time)) error {
	var at store.Place
	for {
		var page []*rec
		scanned, past := 0, false
		err := v.rd.ReadHistory(v.room, at, waitingBatch, func(h store.ReadRecord, referenced bool) {
			scanned++
			at = store.Place{Created: h.Fields.Created, Author: h.Author, Seq: h.Fields.Seq, ID: h.ID}
			past = past || !h.Fields.Created.After(since)
			if !past && !v.hidden(h.Author) && len(h.Fields.To) > 0 {
				page = append(page, v.cacheMessage(h, referenced))
			}
		})
		if err != nil {
			return err
		}
		for _, h := range page {
			item, err := v.threadItem(h)
			if err != nil {
				return err
			}
			if item.kind != EntryMessage {
				continue
			}
			for _, to := range h.f.To {
				visit(to, h.f.Created)
			}
		}
		if past || scanned < waitingBatch {
			return nil
		}
	}
}
