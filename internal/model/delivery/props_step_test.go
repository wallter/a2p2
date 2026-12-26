package delivery

import (
	"fmt"
)

func (h *harness) step(o op) {
	w := h.w
	w.Tick++
	a, b := h.ids[o.a], h.ids[o.b]
	if a == "" || (b == "" && pair(o.k)) {
		h.record()
		h.check()
		return
	}
	ma := w.Machine(a)
	switch o.k {
	case opSendTo, opSendAll:
		msg := Msg{Body: fmt.Sprintf("m%d", len(h.writeIdx)+1), To: []Addr{at(b)}}
		if o.k == opSendAll {
			msg.To = nil
		}
		if id, err := w.Send(a, ag(a), msg); err == nil {
			h.wrote(a, id)
		}
	case opPull, opPullLimit1, opPullLost:
		opt := PullOpt{}
		if o.k == opPullLimit1 {
			opt.Limit = 1
		}
		if o.k == opPullLost {
			opt.LostReply = true
		}
		r, err := w.Pull(a, b, opt)
		if err == nil && !opt.LostReply && r.Sent != r.Stored && !h.hostile[b] {
			h.fail("Q12: %s pulled from %s: %+v; a page slot went on something refused", a, b, r)
		}
		h.exchanged(a, b, r)
		if err == nil && o.k == opPull {
			h.completePull(a, b)
		}
	case opOffer:
		r, err := w.Pull(a, b, PullOpt{Offer: true})
		if err == nil && r.Sent != r.Stored && !h.hostile[b] {
			h.fail("Q12: %s pulled from %s with an offer: %+v", a, b, r)
		}
		h.exchanged(a, b, r)
		if err == nil {
			h.completePull(a, b)
		}
	case opHold:
		if len(w.pending) == 0 {
			_, _ = w.Hold(a, b, PullOpt{})
		}
	case opRelease:
		if len(w.pending) > 0 {
			x := w.pending[0]
			r, _ := w.Release(0)
			h.exchanged(x.puller, x.server, r)
		}
	case opRemove:
		_ = w.Remove(a, b)
	case opVoid:
		_ = w.VoidAdmission(a, b)
	case opLearn:
		_, _ = w.Learn(a)
	case opToggle:
		if ma.Awake {
			w.Sleep(a)
		} else {
			w.Wake(a)
		}
	case opCrash:
		w.Crash(a)
	case opRead:
		h.read(a, false)
	case opPartialRead:
		h.read(a, true)
	case opPeekCrash:
		if ma.Awake {
			before := map[string][]Entry{}
			for _, g := range ma.agents {
				v, _ := w.Inbox(a, g)
				for _, e := range v.Entries {
					h.checkShown(ma, g, e)
				}
				before[g] = v.Entries
			}
			w.Crash(a)

			for _, g := range ma.agents {
				v, _ := w.Inbox(a, g)
				if fmt.Sprint(keysLate(v.Entries)) != fmt.Sprint(keysLate(before[g])) {
					h.fail("D3: after a crash before confirming, %s/%s shown %v, before %v", a, g, keysLate(v.Entries), keysLate(before[g]))
				}
			}
		}
	case opHandle:
		if !ma.Awake {
			break
		}
		for _, id := range h.logs[a][ag(a)].shown {
			key := string(a) + "|" + string(id)
			if h.handledBy[key] {
				continue
			}
			if r, err := w.Handle(a, ag(a), id); err == nil {
				h.handledBy[key] = true
				h.wrote(a, r)
				break
			}
		}
	case opAdvance:
		w.Advance(h.advance)
	case opSkew:
		i := h.skewAt[a] % len(skewSteps)
		h.skewAt[a]++
		if w.Machine(a).Skew-skewSteps[i] > Day {
			h.restored[a] = true // it begins a new stream, as after a restore
		}
		w.SetSkew(a, skewSteps[i])
	case opBackup:
		h.backup(a)
	case opRestore:
		s := h.snaps[a]
		w.Restore(a, s.snap)
		h.restored[a] = true
		for ag, l := range s.logs {
			h.logs[a][ag] = l.clone()
		}
		h.should[a] = map[RecordID]bool{}
		for r := range s.should {
			h.should[a][r] = true
		}
	case opWithdraw, opReplace:
		if !ma.Awake {
			break
		}
		if t := h.newestOwnMessage(ma); t != "" {
			var id RecordID
			var err error
			if o.k == opWithdraw {
				id, err = w.Withdraw(a, ag(a), t)
			} else {
				id, err = w.Replace(a, ag(a), t, "new text")
			}
			if err == nil {
				h.wrote(a, id)
			}
		}
	case opDiskLost:
		if !w.members[a] {
			break
		}
		n := w.DiskLost(a)
		w.Machine(n).NoInbound = o.a == h.outSlot
		h.ids[o.a] = n
		h.addMachine(n)
		h.backup(n)
	case opWithhold:
		var best *Record
		for _, x := range ma.st.recs {
			if x.rec.Author != a && (best == nil || h.writeIdx[x.rec.ID] > h.writeIdx[best.ID]) {
				best = x.rec
			}
		}
		if best != nil {
			w.Withhold(a, best.ID)
		}
	case opAdmit:
		if h.ids[3] != "" {
			_, _ = w.Grant(h.ids[3], a, o.b != 0)
			break
		}
		if _, err := w.Grant("D", a, o.b != 0, "d"); err == nil {
			w.SetSkew("D", 0)
			h.ids[3] = "D"
			h.addMachine("D")
			h.backup("D")
		}
	}
	h.record()
	h.check()
}

func keysLate(es []Entry) []string {
	var out []string
	for _, e := range es {
		out = append(out, fmt.Sprintf("%s/%v", e.Key, e.Late))
	}
	return out
}

func (h *harness) checkShown(m *Machine, a string, e Entry) {
	if e.Kind != Shown {
		return
	}
	if x := m.get(e.Record); x.dropped != Live || m.withdrawnRef(x.rec.ID, x.rec.Author) {
		h.fail("Q10: %s/%s shown %s whose text is %v", m.ID, a, e.Record, x.dropped)
	}
}
