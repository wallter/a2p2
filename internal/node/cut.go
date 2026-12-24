package node

import (
	"strings"

	"github.com/wallter/a2p2/internal/store"
)

// A message counts as read once its whole current text was given to the agent
// and the agent's program reported that it delivered it (D207). Program and
// daemon call `seen` for that. A page may cut a text to fit. cutTexts is the one
// place that says whether the agent may lack the rest of it: confirming by seen,
// by the next wait, by a reply and by a handled report all ask it. A message
// whose list of files is still to come is lacking in the same way.

// cutTexts are the receipts of an agent in a room whose text was once cut.
type cutTexts []store.Shown

func (v *roomView) cutTexts(agent string) (cutTexts, error) {
	return v.rd.CutShown(agent, v.room)
}

// lacks says whether the rest of version ver of a message, or of the entry with
// that key, may not have reached the agent. reported: the call is itself the
// report that the text was delivered, so that a read gave it whole is enough.
func (c cutTexts) lacks(id, ver string, reported bool) bool {
	for _, x := range c {
		if (x.Key == id || x.Msg == id) && x.Version == ver && ver != "" {
			return !reported || x.How != store.ShownRest
		}
	}
	return false
}

// complete marks in es the entries that give a cut text whole, and returns the
// receipts that say so.
func (c cutTexts) complete(es []Entry) (rows []store.Shown) {
	for i := range es {
		for _, x := range c {
			if !strings.HasPrefix(x.Key, store.TextMarkKey("")) && x.Msg == es[i].ID && x.Version == es[i].Version && es[i].TextCut == 0 && !es[i].FilesPending {
				es[i].Completes = x.Key
				x.How = store.ShownRest
				rows = append(rows, x)
			}
		}
	}
	return rows
}
