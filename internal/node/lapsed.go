package node

import (
	"context"
	"fmt"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// RoomWideFor is how long a room-wide post counts as unread for an agent, from
// when it was written: as long as an agent counts as active after its last use
// of a2p2. After that a session under its label is taken for a new one (D201).
const RoomWideFor = IdleAfter

// entryLapsed is an item no reader gets to see: a post whose time ended unread.
const entryLapsed = "lapsed"

// lapsed is the one place that decides whether a post's time as unread mail is
// over: it names nobody, answers nothing and is as old as RoomWideFor, its
// author's clock against this machine's. The person's mail has no such end.
func (v *roomView) lapsed(agent string, r *rec) bool {
	return r.f.Kind == core.KindMessage && len(r.f.To) == 0 && r.f.Parent == "" &&
		!IsPerson(agent) && v.now.Sub(r.f.Created) >= RoomWideFor
}

// lapsedItem is empty for a post there is nothing to tell the agent about: it
// was shown to it, or its text is not for it.
func (g *agentState) lapsedItem(h *rec) inboxItem {
	if g.listed(h) || h.reason == store.ReasonWithdrawn || h.reason == store.ReasonNotAdmitted {
		return inboxItem{}
	}
	return inboxItem{h: h, kind: entryLapsed, key: expiredMark + h.id}
}

// lapsedShown fills in the wanted items that were shown to the agent and have
// lapsed since, which no walk visits, and says how many.
func (v *roomView) lapsedShown(g *agentState, agent string, wanted map[string]inboxItem) (int, error) {
	n := 0
	for key := range wanted {
		_, id := cutNotice(key)
		h, err := v.get(id)
		if err != nil {
			return n, err
		}
		if h == nil || !v.lapsed(agent, h) || v.hidden(h.author) {
			continue
		}
		if ok, err := v.unconfirmed(g, agent, h); err != nil {
			return n, err
		} else if !ok {
			continue
		}
		item, _, err := v.messageItem(h)
		if err != nil {
			return n, err
		}
		if item.key == key {
			wanted[key] = item
			n++
		}
	}
	return n, nil
}

func (w *inboxWindow) noteLapsed(room string, g *agentState) {
	if w != nil && w.lapsed != nil && len(g.lapsed) > 0 {
		w.lapsed[room] = g.lapsed
	}
}

func (w *inboxWindow) lapsedCount() int {
	n := 0
	for _, ids := range w.lapsed {
		n += len(ids)
	}
	return n
}

// OlderPosts names what lapsed unread, without where to find it.
func OlderPosts(n int) string {
	if n == 1 {
		return "1 older room post"
	}
	return fmt.Sprintf("%d older room posts", n)
}

// toldLapsed records that the agent was told of these posts, as a confirmed
// notice of their end, so that no later read counts them again.
func (m *Machine) toldLapsed(ctx context.Context, agent string, byRoom map[string][]string) error {
	for room, ids := range byRoom {
		err := m.st.Seen(ctx, agent, room, func(rd *store.Reader) (p store.SeenPlan, err error) {
			if gen, err := rd.RoomGen(room); err != nil || gen == 0 {
				return p, err // left meanwhile
			}
			for _, id := range ids {
				p.Reads = append(p.Reads, store.Read{Key: expiredMark + id, Msg: id})
			}
			return p, nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}
