package delivery

import (
	"sort"
)

func (m *Machine) threadEntry(h *held) *Entry {
	switch h.dropped {
	case Expired:
		return m.entry(h, ExpiredNotice, "x:"+string(h.rec.ID))
	case Live:
		text, ver, wait := m.currentText(h)
		if wait != nil {
			return nil // an edit is known and its text is not here: the old one is not shown
		}
		if m.newestExpired(ver) {
			return m.entry(h, ExpiredNotice, "x:"+string(h.rec.ID))
		}
		e := m.entry(h, Shown, string(h.rec.ID))
		e.Text, e.Version = text, ver
		e.Files, e.FilesPending = m.filesOf(e.Version)
		return e
	}
	return nil
}

func sortEntries(es []Entry) {
	sort.Slice(es, func(i, j int) bool {
		a, b := es[i], es[j]
		switch {
		case a.Created != b.Created:
			return a.Created < b.Created
		case a.Pos.Stream.Author != b.Pos.Stream.Author:
			return a.Pos.Stream.Author < b.Pos.Stream.Author
		case a.Pos.Seq != b.Pos.Seq:
			return a.Pos.Seq < b.Pos.Seq
		}
		return a.Record < b.Record
	})
}

func (w *World) Thread(id MachineID, root RecordID) []Entry {
	m := w.machines[id]
	m.prune(w.Now)
	var out []Entry
	for _, h := range m.st.recs {
		r := h.rec
		if r.Kind != Message || (r.ID != root && r.Thread != root) {
			continue
		}
		if e := m.threadEntry(h); e != nil {
			out = append(out, *e)
		}
	}
	sortEntries(out)
	return out
}

func (w *World) Branch(id MachineID, under RecordID) []Entry {
	m := w.machines[id]
	m.prune(w.Now)
	var out []Entry
	queue := []RecordID{under}
	done := map[RecordID]bool{}
	for len(queue) > 0 {
		x := queue[0]
		queue = queue[1:]
		if done[x] {
			continue
		}
		done[x] = true
		if h := m.get(x); h != nil {
			if e := m.threadEntry(h); e != nil {
				out = append(out, *e)
			}
		}
		queue = append(queue, m.st.children[x]...)
	}
	sortEntries(out)
	return out
}
