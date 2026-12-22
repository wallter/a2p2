package node

import (
	"fmt"
	"slices"

	"github.com/wallter/a2p2/internal/core"
)

// addressedTo says whether an unread entry is for the agent itself, not for the
// whole room: its message names it, or it is the outcome of its own request.
func (e Entry) addressedTo(self, agent string) bool {
	return e.Kind == EntryRequest || slices.Contains(e.To, core.Addressee{Node: self, Agent: agent})
}

// itemFor is addressedTo without rendering the entry.
func (v *roomView) itemFor(i inboxItem, agent string) (bool, error) {
	h := i.h
	if h.f.Kind != core.KindMessage {
		t, err := v.get(h.f.Ref)
		if err != nil || t == nil {
			return false, err
		}
		h = t
	}
	return slices.Contains(h.f.To, core.Addressee{Node: v.self, Agent: agent}), nil
}

func countToYou(es []Entry) int {
	n := 0
	for i := range es {
		if es[i].ToYou {
			n++
		}
	}
	return n
}

// ToYouWords splits a count of unread mail: how much names the reader, and how
// much is to the whole room.
func ToYouWords(unread, toYou int) string {
	switch {
	case unread <= 0:
		return ""
	case toYou <= 0:
		return "to the room"
	case toYou >= unread:
		return "for you"
	}
	return fmt.Sprintf("%d for you, %d to the room", toYou, unread-toYou)
}
