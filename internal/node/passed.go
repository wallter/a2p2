package node

import (
	"slices"

	"github.com/wallter/a2p2/internal/store"
)

// passed returns the keys of the listed messages that the agent's cursor has
// passed since: another session confirmed other mail, and one of these was
// withdrawn, confirmed or handled, or lapsed. The walk that passed it may have
// passed its withdrawal too, unsaid as nothing said yet that it was shown, so
// the read must not show it.
func passed(rd *store.Reader, agent, room string, es []Entry) (map[string]bool, error) {
	cs, err := rd.Cursors(agent, room)
	if err != nil {
		return nil, err
	}
	pos := make(map[streamKey]int64, len(cs))
	for _, c := range cs {
		pos[streamKey{c.Author, c.Epoch}] = c.Pos
	}
	keys := map[string]bool{}
	for _, e := range es {
		if e.Kind == EntryMessage && e.Seq <= pos[streamKey{e.FromNode, e.Epoch}] {
			keys[e.Key] = true
		}
	}
	return keys, nil
}

func withoutKeys(es []Entry, keys map[string]bool) []Entry {
	return slices.DeleteFunc(slices.Clone(es), func(e Entry) bool { return keys[e.Key] })
}
