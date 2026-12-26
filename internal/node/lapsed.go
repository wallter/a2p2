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

// lapsed is the one place that decides whether a post's time as unread mail is
// over: it names nobody, answers nothing and is as old as RoomWideFor, its
// author's clock against this machine's, or its text expired, which stays so if
// the clock is set back. The person's mail has no such end.
func (v *roomView) lapsed(agent string, r *rec) bool {
	return r.f.Kind == core.KindMessage && len(r.f.To) == 0 && r.f.Parent == "" &&
		!IsPerson(agent) && (r.reason == store.ReasonExpired || v.now.Sub(r.f.Created) >= RoomWideFor)
}

// noteLapsed counts a lapsed post that the walk passes, unless the agent was
// shown it or its text is not for it.
func (g *agentState) noteLapsed(h *rec) {
	if !g.listed(h) && h.reason != store.ReasonWithdrawn && h.reason != store.ReasonNotAdmitted {
		g.lapsed++
	}
}

// OlderPosts names what lapsed unread, without where to find it.
func OlderPosts(n int) string {
	if n == 1 {
		return "1 older room post"
	}
	return fmt.Sprintf("%d older room posts", n)
}

// passLapsed moves the agent's cursors past the lapsed posts that a read met in
// these rooms and says how many they passed, so none is counted twice. It is
// best effort: a read does not fail for it.
func (m *Machine) passLapsed(ctx context.Context, agent string, rooms []string) int {
	n := 0
	for _, room := range rooms {
		if _, older, err := m.seen(ctx, room, agent, nil, false); err == nil {
			n += older
		}
	}
	return n
}
