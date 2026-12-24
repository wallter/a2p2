package delivery

func (m *Machine) insert(r *Record, body string, hasBody bool, now Time) {
	st := m.st
	st.stored++
	h := &held{rec: r, order: st.stored}
	st.recs[r.ID] = h
	s := r.Stream()
	if st.at[s] == nil {
		st.at[s] = map[int]RecordID{}
	}
	st.at[s][r.Seq] = r.ID
	st.contig[s] = r.Seq
	switch r.Kind {
	case Withdraw:
		st.withdrawn[r.Ref] = append(st.withdrawn[r.Ref], r.ID)
		if t := st.recs[r.Ref]; t != nil && t.rec.Kind != Message {
			break
		}
		for _, id := range append([]RecordID{r.Ref}, st.replaced[r.Ref]...) {
			if t := st.recs[id]; t != nil && t.rec.Author == r.Author {
				m.setBody(t, "", false, now)
			}
		}
	case Replace:
		st.replaced[r.Ref] = append(st.replaced[r.Ref], r.ID)
	case Handled:
		st.handled[r.Ref] = append(st.handled[r.Ref], r.ID)
	case Message:
		if r.Parent != "" {
			st.children[r.Parent] = append(st.children[r.Parent], r.ID)
		}
	}
	m.setBody(h, body, hasBody, now)
	m.dropFiles(now)
}

func (m *Machine) accept(w *World, it wire) (stored, fork bool) {
	r := it.rec
	if !m.st.view.ever[r.Author] || r.verify(w.keys, it.body, it.hasBody) != nil {
		return false, false
	}
	if w.FutureSlack > 0 && r.Created > m.clock(w.Now)+w.FutureSlack {
		return false, false
	}
	if h, ok := m.st.recs[r.ID]; ok {
		if h.dropped == Missing && it.hasBody {
			m.setBody(h, it.body, true, w.Now)
			return h.dropped == Live, false
		}
		return false, false
	}
	s := r.Stream()
	c := m.contigOf(s)
	if r.Seq <= c {
		return false, m.st.at[s][r.Seq] != r.ID
	}
	if r.Seq != c+1 {
		return false, false
	}
	if r.Seq > 1 && m.st.at[s][r.Seq-1] != r.Prev {
		return false, true
	}
	for _, l := range r.Links {
		if x := m.at(l.At); x == nil || x.rec.ID != l.ID {
			return false, false
		}
	}
	m.insert(r, it.body, it.hasBody, w.Now)
	return true, false
}

func (m *Machine) observe(peer MachineID, s Summary, authors map[MachineID]bool, now Time, tick int) {
	m.st.obs[peer] = observation{reportTime: reportTime{now, tick}, Have: s, Authors: authors}
	m.notePositions(peer, s, authors, now, false)
}

func (m *Machine) observePart(peer MachineID, s Summary, authors map[MachineID]bool, now Time, tick int) {
	old := m.st.obs[peer]
	o := observation{
		reportTime: reportTime{now, tick}, earlier: map[MachineID]reportTime{},
		Have: Summary{}, Authors: map[MachineID]bool{},
	}
	for a := range old.Authors {
		if !authors[a] {
			o.earlier[a] = old.when(a)
			o.Authors[a] = true
		}
	}
	for a := range authors {
		o.Authors[a] = true
	}
	for sid, h := range old.Have {
		if !authors[sid.Author] {
			if old.Authors == nil {
				o.earlier[sid.Author] = old.when(sid.Author)
				o.Authors[sid.Author] = true
			}
			o.Have[sid] = h
		}
	}
	for sid, h := range s {
		if authors[sid.Author] {
			o.Have[sid] = h
		}
	}
	m.st.obs[peer] = o
	m.notePositions(peer, s, authors, now, true)
}

func (m *Machine) notePositions(peer MachineID, s Summary, authors map[MachineID]bool, now Time, partial bool) {
	takes := func(a MachineID) bool { return authors == nil || authors[a] }
	for sid, h := range s {
		if !takes(sid.Author) {
			continue
		}
		switch k := m.st.known[sid]; {
		case h.Contig > k.Seq:
			m.st.known[sid] = known{Seq: h.Contig, At: now, From: peer}
		case k.From == peer && h.Contig < k.Seq:
			if o, ok := m.otherKnown(sid, peer); ok && o.Seq > h.Contig {
				m.st.known[sid] = o
			} else {
				m.st.known[sid] = known{Seq: h.Contig, At: now, From: peer}
			}
		}
	}
	for sid, k := range m.st.known {
		if partial && !takes(sid.Author) {
			continue
		}
		if _, ok := s[sid]; k.From == peer && (!ok || !takes(sid.Author)) {
			if o, ok := m.otherKnown(sid, peer); ok {
				m.st.known[sid] = o
			} else {
				delete(m.st.known, sid)
			}
		}
	}
}

func (m *Machine) otherKnown(sid StreamID, peer MachineID) (known, bool) {
	var best known
	for q, o := range m.st.obs {
		if q == peer || o.Authors != nil && !o.Authors[sid.Author] {
			continue
		}
		h, ok := o.Have[sid]
		if !ok || h.Contig <= 0 {
			continue
		}
		at := o.when(sid.Author).At
		if h.Contig > best.Seq || h.Contig == best.Seq && (at > best.At || at == best.At && q < best.From) {
			best = known{Seq: h.Contig, At: at, From: q}
		}
	}
	return best, best.Seq > 0
}
