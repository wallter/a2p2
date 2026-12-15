package node

// A room's (limit+1)th matching entry cannot make the combined page.
// Keep the oldest matches as we walk, counting everything left out. A
// nil window keeps the entire listing (questions, watches and marks).
type inboxWindow struct {
	limit  int
	filter inboxFilter
	more   int
	nodes  map[string]bool
}

func newInboxWindow(f inboxFilter, limit int) *inboxWindow {
	return &inboxWindow{limit: limit, filter: f, nodes: make(map[string]bool)}
}

func (w *inboxWindow) add(es []Entry, e Entry) []Entry {
	if w == nil {
		return append(es, e)
	}
	// Even a filtered or off-page addressee can make a machine ID
	// ambiguous. Include the same keys as entryNodes on the full listing.
	w.nodes[e.FromNode] = true
	for _, a := range e.To {
		w.nodes[a.Node] = true
	}
	if !w.filter.match(e) {
		return es
	}
	// Sort in batches to bound scratch space even for out-of-order streams.
	es = append(es, e)
	if len(es) >= 2*w.limit {
		return w.trim(es)
	}
	return es
}

func (w *inboxWindow) trim(es []Entry) []Entry {
	if w == nil || len(es) <= w.limit {
		return es
	}
	sortEntries(es)
	w.more += len(es) - w.limit
	clear(es[w.limit:])
	return es[:w.limit]
}
