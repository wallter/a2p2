package delivery

import (
	"slices"
	"sort"
)

func (m *Machine) streams() []StreamID {
	var out []StreamID
	for s := range m.st.contig {
		out = append(out, s)
	}
	began := func(s StreamID) Time { return m.at(Pos{s, 1}).rec.Created }
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Author != b.Author || began(a) == began(b) {
			return a.less(b)
		}
		return began(a) < began(b)
	})
	return out
}

func (m *Machine) late(heads map[MachineID][]RecordID, r *Record) bool {
	for _, id := range heads[r.Author] {
		if h := m.get(id); h != nil && !m.descends(r, h.rec) {
			return true
		}
	}
	return false
}

func (m *Machine) addHead(heads map[MachineID][]RecordID, r *Record) {
	var keep []RecordID
	for _, id := range heads[r.Author] {
		if h := m.get(id); h != nil && !m.descends(r, h.rec) && !m.descends(h.rec, r) {
			keep = append(keep, id)
		} else if h != nil && m.descends(h.rec, r) {
			return
		}
	}
	heads[r.Author] = append(keep, r.ID)
}

func (m *Machine) walk(g *agentState, agent string, advance bool, now Time) ([]Entry, map[StreamID]int, []Gap) {
	pos := copyInts(g.cursor)
	gone := map[RecordID]RecordID{} // the withdrawal that tells each message's end
	heads := copyHeads(g.heads)
	var entries []Entry
	wait := map[StreamID]Gap{}
	streams := m.streams()
	for progress := true; progress; {
		progress = false
		for _, s := range streams {
			for {
				n := pos[s] + 1
				h := m.at(Pos{s, n})
				if h == nil {
					break
				}
				r := h.rec
				linked := true
				for _, l := range r.Links {
					if pos[l.At.Stream] < l.At.Seq {
						linked = false
					}
				}
				if !linked {
					wait[s] = Gap{Stream: s, Have: m.contigOf(s), Known: m.contigOf(s), Link: true}
					break
				}
				e, block := m.decide(g, agent, h, heads, gone, now)
				if block != nil {
					wait[s] = Gap{Stream: s, Have: m.contigOf(s), Known: m.contigOf(s), Text: true, At: *block}
					break
				}
				delete(wait, s)
				if e != nil {
					if advance {
						break
					}
					entries = append(entries, *e)
					m.addHead(heads, r)
				}
				pos[s] = n
				progress = true
			}
		}
	}
	var gaps []Gap
	for s, k := range m.st.known {
		if c := m.contigOf(s); k.Seq > c {
			gaps = append(gaps, Gap{Stream: s, Have: c, Known: k.Seq, Since: k.At})
		}
	}
	for _, g := range wait {
		gaps = append(gaps, g)
	}
	sort.Slice(gaps, func(i, j int) bool { return gaps[i].Stream.less(gaps[j].Stream) })
	return entries, pos, gaps
}

func (w *World) Inbox(id MachineID, agent string) (View, error) {
	m, err := w.awake(id)
	if err != nil {
		return View{}, err
	}
	g := m.st.agents[agent]
	if g == nil {
		return View{}, ErrNoMachine
	}
	var es []Entry
	for _, id := range g.told {
		if k := "v:" + string(id); !g.seen[k] {
			es = append(es, Entry{Key: k, Kind: VoidedNotice, Record: id, Message: id})
		}
	}
	e, _, gaps := m.walk(g, agent, false, w.Now)
	return View{Entries: append(es, e...), Waiting: gaps}, nil
}

func (w *World) List(id MachineID, agent string) (View, error) {
	v, err := w.Inbox(id, agent)
	if err != nil {
		return v, err
	}
	return v, w.Listed(id, agent, v.Entries)
}

func (w *World) Listed(id MachineID, agent string, es []Entry) error {
	m, err := w.awake(id)
	if err != nil {
		return err
	}
	g := m.st.agents[agent]
	if g == nil {
		return ErrNoMachine
	}
	es = slices.DeleteFunc(slices.Clone(es), func(e Entry) bool { // a change of it may be passed too
		return e.Kind == Shown && e.Pos.Seq <= g.cursor[e.Pos.Stream]
	})
	for _, e := range es {
		g.receipts[e.Key] = e.Version
	}
	g.noteShown(es)
	return nil
}

func (g *agentState) noteShown(es []Entry) {
	for _, e := range es {
		if e.Kind == Shown || e.Kind == ReplacedNotice {
			g.shown[e.Message] = true
			g.shownVer[e.Version] = true
		}
	}
}

func (w *World) Seen(id MachineID, agent string, entries []Entry) error {
	_, err := w.Confirm(id, agent, entries)
	return err
}

func (w *World) Confirm(id MachineID, agent string, entries []Entry) ([]bool, error) {
	m, err := w.awake(id)
	if err != nil {
		return nil, err
	}
	g := m.st.agents[agent]
	if g == nil {
		return nil, ErrNoMachine
	}
	v, err := w.Inbox(id, agent)
	if err != nil {
		return nil, err
	}
	now := v.Entries
	for _, e := range entries { // a message as it was shown, whatever became of it
		if h := m.get(e.Message); h != nil && e.Kind == Shown && h.dropped != NotAdmitted && m.unconfirmed(g, agent, h.rec) {
			x := m.entry(h, Shown, e.Key)
			x.Version = e.Version
			now = append(now, *x)
		}
	}
	ok := make([]bool, len(entries))
	var accept []Entry
	for i, e := range entries {
		if v, listed := g.receipts[e.Key]; !listed || v != e.Version {
			continue
		}
		for _, x := range now {
			if x.Key == e.Key && x.Version == e.Version {
				ok[i] = true
				accept = append(accept, x)
				break
			}
		}
	}
	for _, e := range accept {
		g.seen[e.Key] = true
		switch e.Kind {
		case Shown:
			g.seenMsg[e.Record] = e.Version
		case ReplacedNotice:
			g.seenMsg[e.Message] = e.Record
		}
		if r := m.get(e.Record); r != nil {
			m.addHead(g.heads, r.rec)
		}
	}
	_, pos, _ := m.walk(g, agent, true, w.Now)
	g.cursor = pos
	return ok, nil
}

func (w *World) Showed(id MachineID, agent string, es []Entry) error {
	m, err := w.awake(id)
	if err != nil {
		return err
	}
	g := m.st.agents[agent]
	if g == nil {
		return ErrNoMachine
	}
	g.noteShown(es)
	return nil
}
