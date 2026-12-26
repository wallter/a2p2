// Asking once, for all rooms, which of them an agent need not look into.

package node

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/wallter/a2p2/internal/store"
)

func (x *mailIndex) silentRooms(rd *store.Reader, agent, self string, rooms []string) (map[string]string, error) {
	silent, err := rd.SilentRooms(agent, self, rooms, func(room string) int64 { return x.silentAt(rd, agent, room) })
	if err != nil || agent != HumanLabel || len(silent) == 0 {
		return silent, err
	}
	return silent, rd.RoomsWithOpenQuestions(slices.Collect(maps.Keys(silent)), func(room string) { delete(silent, room) })
}

// silentRooms returns the rooms that hold nothing for the agent to read, neither
// mail nor the outcome of a request of its own, with its level there. An agent
// that is not registered has none: the look at the first room says so.
func (m *Machine) silentRooms(ctx context.Context, agent string, rooms []string) (silent map[string]string, err error) {
	err = m.st.View(ctx, func(rd *store.Reader) error {
		if silent, err = m.mail.silentRooms(rd, agent, m.ID, rooms); err != nil {
			return err
		}
		one := ""
		switch {
		case len(silent) == 0:
			return nil
		case len(rooms) == 1:
			one = rooms[0]
		}
		return rd.UnconfirmedSends(one, agent, func(q store.Request, _ store.SendDraft) { delete(silent, q.Room) })
	})
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	return silent, err
}

func idsOf(rooms []store.LogRoom) []string {
	out := make([]string, len(rooms))
	for i, r := range rooms {
		out[i] = r.ID
	}
	return out
}
