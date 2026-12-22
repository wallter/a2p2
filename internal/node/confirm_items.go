package node

import (
	"errors"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

var errItemsFound = errors.New("all requested inbox items found")

// shownMessages fills in the wanted messages at the version the agent was
// shown, and says how many. What became of one since does not matter: it was
// edited or withdrawn, which the agent is told next, or it lapsed.
func (v *roomView) shownMessages(g *agentState, agent string, wanted map[string]inboxItem) (int, error) {
	n := 0
	for key := range wanted {
		h, err := v.get(key)
		if err != nil {
			return n, err
		}
		if h == nil || h.f.Kind != core.KindMessage || h.reason == store.ReasonNotAdmitted || v.hidden(h.author) {
			continue
		}
		ver, err := v.get(g.receipts[key])
		if err != nil {
			return n, err
		}
		ok, err := v.unconfirmed(g, agent, h)
		if err != nil {
			return n, err
		}
		if ok && ver != nil {
			wanted[key] = inboxItem{h: h, ver: ver, kind: EntryMessage, key: key}
			n++
		}
	}
	return n, nil
}

func (v *roomView) confirmationItems(g *agentState, agent string, reads []store.Read) (map[string]inboxItem, error) {
	byKey := make(map[string]inboxItem, min(len(reads), len(g.receipts)))
	for _, r := range reads {
		if listed, ok := g.receipts[r.Key]; ok && listed == r.Version {
			byKey[r.Key] = inboxItem{}
		}
	}
	left := len(byKey)
	n, err := v.shownMessages(g, agent, byKey)
	if left -= n; err != nil || left == 0 {
		return byKey, err
	}
	_, _, err = v.walk(g, agent, func(item inboxItem) error {
		if prior, want := byKey[item.key]; want && prior.h == nil {
			byKey[item.key] = item
			left--
			if left == 0 {
				return errItemsFound
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, errItemsFound) {
		return nil, err
	}
	return byKey, nil
}
