package delivery

func (h *harness) read(id MachineID, half bool) {
	m := h.w.Machine(id)
	if !m.Awake || m.Gone {
		return
	}
	for _, a := range m.agents {
		v, err := h.w.List(id, a)
		if err != nil {
			h.fail("inbox: %v", err)
			return
		}
		es := v.Entries
		if half {
			es = es[:len(es)/2]
		}
		l := h.logs[id][a]
		for _, e := range es {
			if e.Kind == VoidedNotice {
				if l.keys[e.Key] || !l.keys[string(e.Record)] {
					h.fail("R1: %s/%s told of a voided message it was not shown, or twice", id, a)
				}
				l.keys[e.Key] = true
				continue
			}
			h.checkShown(m, a, e)
			if l.keys[e.Key] {
				h.fail("Q1: %s/%s shown %s %s twice", id, a, e.Kind, e.Key)
			}
			l.keys[e.Key] = true
			s := e.Pos.Stream
			if e.Pos.Seq <= l.lastSeq[s] {
				h.fail("Q2: %s/%s shown %v after seq %d", id, a, e.Pos, l.lastSeq[s])
			}
			l.lastSeq[s] = e.Pos.Seq
			wi := h.writeIdx[e.Record]
			if want := h.wantLate(l, h.recs[e.Record]); e.Late != want {
				h.fail("Q2: %s/%s shown %s's record #%d with late=%v, want %v", id, a, s.Author, wi, e.Late, want)
			}
			if wi < l.lastWrite[s.Author] && !e.Late {
				h.fail("Q2: %s/%s shown %s's record #%d after #%d, not marked late", id, a, s.Author, wi, l.lastWrite[s.Author])
			}
			if e.Late && !h.restored[s.Author] {
				h.fail("Q2: late flag without a restore of %s, or its clock set back", s.Author)
			}
			if wi > l.lastWrite[s.Author] {
				l.lastWrite[s.Author] = wi
			}
			l.confirmed[s.Author] = append(l.confirmed[s.Author], e.Record)
			if e.Kind == Shown {
				l.shown = append(l.shown, e.Record)
			}
		}
		if err := h.w.Seen(id, a, es); err != nil {
			h.fail("seen: %v", err)
		}
	}
}

func (h *harness) record() {
	for id, m := range h.w.machines {
		if m.Gone {
			continue
		}
		hm := h.history[id]
		if hm == nil {
			hm = map[RecordID]map[int]bool{}
			h.history[id] = hm
		}
		for rid, x := range m.st.recs {
			if x.dropped != Live {
				continue
			}
			if hm[rid] == nil {
				hm[rid] = map[int]bool{}
			}
			hm[rid][h.w.Tick] = true
		}
	}
}

func (h *harness) check() {
	w := h.w
	if w.Forks != 0 {
		h.fail("fork: %d", w.Forks)
	}
	for _, id := range w.order {
		m := w.Machine(id)
		if m.Gone {
			continue
		}

		for _, x := range m.st.recs {
			if x.rec.Author != id && !m.st.view.ever[x.rec.Author] {
				h.fail("R1: %s holds a record by %s, never a member in its view", id, x.rec.Author)
			}
		}
	}
	for _, id := range w.Members() {
		m := w.Machine(id)

		n := 0
		for s, c := range m.st.contig {
			for k := 1; k <= c; k++ {
				x := m.at(Pos{s, k})
				if x == nil {
					h.fail("Q8: %s has a hole at %v.%d", id, s, k)
					continue
				}
				n++
				for _, ln := range x.rec.Links {
					if l := m.at(ln.At); l == nil || l.rec.ID != ln.ID {
						h.fail("Q8: %s holds %v without its link %v", id, x.rec.Pos(), ln.At)
					}
				}
			}
		}
		if n != len(m.st.recs) {
			h.fail("Q8: %s holds %d records outside its prefixes", id, len(m.st.recs)-n)
		}
		for rid, x := range m.st.recs {

			if m.Awake && !m.reasonHolds(x, w.Now) {
				h.fail("Q11: %s holds %s as %v without evidence", id, rid, x.dropped)
			}

			if x.dropped == Live && m.Awake && m.textGone(x.rec, w.Now) != Live {
				h.fail("Q9/Q10: %s keeps text of %s that is %v", id, rid, m.textGone(x.rec, w.Now))
			}
		}

		for rid := range h.should[id] {
			if m.st.recs[rid] == nil && m.st.view.ever[h.recs[rid].Author] {
				h.fail("Q5: %s lacks %s, carried to it by a chain of complete pulls", id, rid)
			}
		}

		for peer, ob := range m.st.obs {
			for rid, x := range m.st.recs {

				tick := ob.when(x.rec.Pos().Stream.Author).Tick
				if ob.Have.HoldsBody(x.rec.Pos()) && !h.history[peer][rid][tick-1] && !h.history[peer][rid][tick] {
					h.fail("Q7: %s says %s held %s at tick %d; it did not", id, peer, rid, tick)
				}
			}
		}

		for _, a := range m.agents {
			g := m.st.agents[a]
			l := h.logs[id][a]
			for s, c := range g.cursor {
				for k := g.early[s] + 1; k <= c; k++ {
					x := m.at(Pos{s, k})
					if x == nil {
						h.fail("Q6: %s/%s cursor past a position not held: %v.%d", id, a, s, k)
						continue
					}
					rid := x.rec.ID
					if !relevant(x.rec, id, a) || !g.inTime(x.rec, id, a) || m.lapsed(x, h.w.Now) || l.keys[string(rid)] ||
						l.keys["x:"+string(rid)] || x.dropped == Withdrawn || x.dropped == NotAdmitted ||
						h.handledBy[string(id)+"|"+string(rid)] {
						continue
					}
					h.fail("Q6: %s/%s silently passed %v.%d (%v)", id, a, s, k, x.dropped)
				}
			}
		}
	}
}

func (h *harness) readableSomewhere(r *Record, to MachineID) bool {
	for _, o := range h.w.Members() {
		if x := h.w.Machine(o).get(r.ID); x != nil && x.dropped == Live && mayRead(h.w.admission[to], r) {
			return true
		}
	}
	return false
}

func (h *harness) pullAll() {
	w := h.w
	members := w.Members()
	for rounds := 0; ; rounds++ {
		if rounds > 4 {
			h.fail("Q4: no convergence after 4 rounds")
			return
		}
		moved := false
		for _, p := range members {
			for _, s := range members {
				if p == s || w.Machine(s).NoInbound {
					continue
				}
				w.Tick++
				r, err := w.Pull(p, s, PullOpt{Offer: true})
				if err != nil {
					h.fail("quiesce pull: %v", err)
				}
				h.exchanged(p, s, r)
				if r.Stored > 0 || r.Offered > 0 {
					moved = true
				}
				h.record()
			}
		}
		h.check()
		if !moved && rounds > 0 {
			return
		}
	}
}

func (h *harness) readAll() {
	for _, id := range h.w.Members() {
		h.w.Tick++
		h.read(id, false)
		h.record()
		h.check()
	}
}

func (h *harness) boundedProgress() {
	w := h.w
	members := w.Members()

	for moved, rounds := true, 0; moved || rounds < 2; rounds++ {
		if rounds > 200 {
			h.fail("Q12: limited pulls did not settle")
			return
		}
		moved = false
		for _, p := range members {
			for _, s := range members {
				if p == s || w.Machine(s).NoInbound {
					continue
				}
				w.Tick++
				r, err := w.Pull(p, s, PullOpt{Limit: 1, Offer: true})
				if err != nil {
					h.fail("bounded pull: %v", err)
				}
				if r.Sent != r.Stored {
					h.fail("Q12: %s from %s: %+v under a page limit", p, s, r)
				}
				h.exchanged(p, s, r)

				moved = moved || r.Stored > 0 || r.Offered > 0
				h.record()
			}
		}
		h.check()
	}
	for _, p := range members {
		for _, s := range members {
			mp, ms := w.Machine(p), w.Machine(s)
			if p != s && len(w.page(ms, p, mp.summary(), mp.takes())) != 0 {
				h.fail("Q12: %s still has records for %s after limited pulls settled", s, p)
			}
			if p != s && ms.NoInbound && len(w.page(ms, p, mp.summary(), mp.takes())) != 0 {
				h.fail("Q15: %s, which only pulls, still has records for %s", s, p)
			}
		}
	}
}

func (h *harness) quiesce() {
	w := h.w
	w.pending = nil
	for _, id := range w.order {
		w.Wake(id)
		for more := true; more && !w.Machine(id).Gone; {
			more, _ = w.Learn(id)
		}
	}
	w.Tick++
	h.record()
	h.check()
	members := w.Members()
	h.boundedProgress()
	for _, id := range members {
		w.Machine(id).withhold = map[RecordID]bool{}
	}
	h.pullAll()
	h.readAll()
	ref := w.Machine(members[0])
	for _, id := range members[1:] {
		m := w.Machine(id)
		if len(m.st.recs) != len(ref.st.recs) {
			h.fail("Q4: %s holds %d records, %s holds %d", id, len(m.st.recs), ref.ID, len(ref.st.recs))
		}
		for rid := range ref.st.recs {
			if m.st.recs[rid] == nil {
				h.fail("Q4: %s lacks %s held by %s", id, rid, ref.ID)
			}
		}
	}
	for _, id := range members {
		m := w.Machine(id)
		for rid, x := range m.st.recs {
			if x.dropped == Missing && h.readableSomewhere(x.rec, id) {
				h.fail("Q4: %s still lacks the text of %s that another member holds", id, rid)
			}
		}
		for _, a := range m.agents {
			v, _ := w.Inbox(id, a)
			if len(v.Entries) != 0 {
				h.fail("Q3: %s/%s still has %d unread after reading", id, a, len(v.Entries))
			}
			lostText := map[MachineID]bool{}
			for _, gp := range v.Waiting {
				if gp.Text {
					lostText[gp.Stream.Author] = true
				}
			}
			for _, gp := range v.Waiting {

				if gp.Link && !lostText[gp.Stream.Author] {
					h.fail("Q3: %s waits forever on the link of %v", id, gp.Stream)
				}
				if gp.Text && h.readableSomewhere(m.at(gp.At).rec, id) {
					h.fail("Q3: %s/%s waits for text another member holds", id, a)
				}
			}
		}
	}

	for _, x := range w.order {
		if w.members[x] || w.Machine(x).Gone {
			continue
		}
		for _, s := range members {
			if _, err := w.Pull(x, s, PullOpt{Offer: true}); err == nil {
				h.fail("Q13: %s, no longer a member, pulled from %s", x, s)
			}
			if _, err := w.Pull(s, x, PullOpt{Offer: true}); err == nil {
				h.fail("Q13: %s pulled from %s, no longer a member", s, x)
			}
		}
	}

	w.Advance(33 * Day)
	h.readAll()
	for _, id := range w.Members() {
		m := w.Machine(id)
		for _, a := range m.agents {
			g := m.st.agents[a]
			for s := range m.st.contig {
				if g.cursor[s] < m.contigOf(s) {
					h.fail("Q3: %s/%s stuck at %v.%d of %d after everything expired", id, a, s, g.cursor[s], m.contigOf(s))
				}
			}
		}
	}
}
