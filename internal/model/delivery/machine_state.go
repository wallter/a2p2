package delivery

import (
	"sort"
)

func (m *Machine) contigOf(s StreamID) int { return m.st.contig[s] }

func (m *Machine) get(id RecordID) *held { return m.st.recs[id] }

func (m *Machine) at(p Pos) *held {
	if id, ok := m.st.at[p.Stream][p.Seq]; ok {
		return m.st.recs[id]
	}
	return nil
}

func (m *Machine) summary() Summary {
	s := Summary{}
	for sid, c := range m.st.contig {
		h := StreamHave{Contig: c}
		for n := 1; n <= c; n++ {
			switch m.st.recs[m.st.at[sid][n]].dropped {
			case Live:
			case Missing:
				h.NoBody, h.Want = append(h.NoBody, n), append(h.Want, n)
			default:
				h.NoBody = append(h.NoBody, n)
			}
		}
		s[sid] = h
	}
	return s
}

func mayRead(adm Admission, r *Record) bool {
	return adm.History || r.Seq > adm.Heads[r.Stream()]
}

func (m *Machine) withdrawnRef(ref RecordID, author MachineID) bool {
	for _, w := range m.st.withdrawn[ref] {
		if h := m.st.recs[w]; h != nil && h.rec.Author == author {
			return true
		}
	}
	return false
}

func (m *Machine) textGone(r *Record, now Time) Reason {
	switch {
	case r.Kind == Message && m.withdrawnRef(r.ID, r.Author),
		r.Kind == Replace && m.withdrawnRef(r.Ref, r.Author):
		return Withdrawn
	case !mayRead(m.st.adm, r):
		return NotAdmitted
	case m.clock(now) >= r.Created+Retention:
		return Expired
	}
	return Live
}

func (m *Machine) reasonHolds(h *held, now Time) bool {
	r := h.rec
	switch h.dropped {
	case Withdrawn:
		return (r.Kind == Message && m.withdrawnRef(r.ID, r.Author)) || (r.Kind == Replace && m.withdrawnRef(r.Ref, r.Author))
	case Expired:
		return true
	case NotAdmitted:
		return !mayRead(m.st.adm, r)
	case Missing:
		return m.textGone(r, now) == Live
	}
	return true
}

func (m *Machine) setBody(h *held, body string, hasBody bool, now Time) {
	if !hasBody && h.rec.BodyHash == hashBody("") {
		body, hasBody = "", true
	}
	if g := m.textGone(h.rec, now); h.dropped == Expired && g != Withdrawn && g != NotAdmitted {
		return
	}
	if g := m.textGone(h.rec, now); g != Live {
		h.dropped, h.body = g, ""
		return
	}
	if hasBody {
		h.dropped, h.body = Live, body
	} else {
		h.dropped, h.body = Missing, ""
	}
}

func (m *Machine) prune(now Time) {
	c := m.clock(now)
	for _, h := range m.st.recs {
		if (h.dropped == Live || h.dropped == Missing) && c >= h.rec.Created+Retention {
			h.dropped, h.body = Expired, ""
		}
	}
	m.dropFiles(now)
}

func (m *Machine) descends(a, b *Record) bool {
	if a.Author != b.Author || a.ID == b.ID {
		return false
	}

	reach := map[StreamID]int{a.Stream(): a.Seq - 1}
	todo := []StreamID{a.Stream()}
	for len(todo) > 0 {
		s := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if reach[s] < 1 && s != a.Stream() {
			continue
		}
		first := m.at(Pos{s, 1})
		if first == nil {
			continue
		}
		for _, l := range first.rec.Links {
			if l.At.Seq > reach[l.At.Stream] {
				reach[l.At.Stream] = l.At.Seq
				todo = append(todo, l.At.Stream)
			}
		}
	}
	return b.Seq <= reach[b.Stream()]
}

func (m *Machine) ownHeads() []Link {
	var cands []*Record
	for s, c := range m.st.contig {
		if s.Author == m.ID && c > 0 {
			cands = append(cands, m.at(Pos{s, c}).rec)
		}
	}
	var out []Link
	for _, a := range cands {
		top := true
		for _, b := range cands {
			if m.descends(b, a) {
				top = false
				break
			}
		}
		if top {
			out = append(out, Link{a.ID, a.Pos()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
