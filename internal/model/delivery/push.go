package delivery

// Push: the answer to a waiting pull carries the records that came since the wait began. Correctness
// never rests on it: what a push misses, or the puller refuses, the next ordinary pull brings.

// waiting is a pull that server holds for puller.
type waiting struct {
	puller, server MachineID
	base           Summary
	takes          map[MachineID]bool
	gen            int
	equal          bool
}

type PushResult struct {
	PullResult
	Pushed []RecordID
	// Closed: the puller holds what the server holds, so no ordinary pull follows.
	Closed bool
	// Plain: the membership changed while the pull waited, so the answer only says that something changed.
	Plain bool
}

// Wait opens a waiting pull. The base of what is pushed later is what the server holds now, or the last push if the
// puller shows that it holds all of that.
func (w *World) Wait(puller, server MachineID) (*waiting, error) {
	p, err := w.awake(puller)
	if err != nil {
		return nil, err
	}
	s, err := w.awake(server)
	if err != nil {
		return nil, err
	}
	if puller == server || s.NoInbound || !p.st.view.now[server] || !s.st.view.now[puller] {
		return nil, ErrNotAllow
	}
	have, pair := p.summary(), [2]MachineID{puller, server}
	x := &waiting{puller: puller, server: server, base: s.summary(), takes: p.takes(), gen: len(s.st.view.applied)}
	if k, ok := w.pushed[pair]; ok && sameSummary(have, k) {
		x.base = k // the puller took all of the last push, so what came since goes with this one
	}
	delete(w.pushed, pair)
	if sameSummary(have, x.base) {
		x.equal = true
		s.observe(p.ID, have, x.takes, w.Now, w.Tick)
	}
	return x, nil
}

// Answer ends a waiting pull. Membership and permission are the server's of this moment, never of when the wait began.
func (w *World) Answer(x *waiting, limit int, lost bool) (PushResult, error) {
	var res PushResult
	p, err := w.awake(x.puller)
	if err != nil {
		return res, err
	}
	s, err := w.awake(x.server)
	if err != nil {
		return res, err
	}
	if !s.st.view.now[x.puller] {
		return res, ErrNotAllow
	}
	if len(s.st.view.applied) != x.gen {
		res.Plain = true
		return res, nil
	}
	items := w.page(s, p.ID, x.base, x.takes)
	if w.tamperPage != nil {
		items = w.tamperPage(s.ID, items)
	}
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	res.Sent = len(items)
	for _, it := range items {
		res.Pushed = append(res.Pushed, it.rec.ID)
		if it.hasBody {
			res.TextTo = append(res.TextTo, it.rec.ID)
		}
	}
	sum := s.summary()
	if w.pushed == nil {
		w.pushed = map[[2]MachineID]Summary{}
	}
	w.pushed[[2]MachineID{x.puller, x.server}] = sum
	if lost {
		return res, nil
	}
	if !p.st.view.now[x.server] {
		return res, ErrNotAllow
	}
	res.take(w, p, items)
	if own := p.summary(); sameSummary(own, sum) {
		res.Closed = true
		p.observe(s.ID, sum, s.takes(), w.Now, w.Tick)
	}
	return res, nil
}

func sameSummary(a, b Summary) bool {
	if len(a) != len(b) {
		return false
	}
	for s, h := range a {
		o, ok := b[s]
		if !ok || o.Contig != h.Contig || !sameInts(o.NoBody, h.NoBody) || !sameInts(o.Want, h.Want) {
			return false
		}
	}
	return true
}

func sameInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// take gives p the items of a page and counts what became of them.
func (r *PullResult) take(w *World, p *Machine, items []wire) {
	for _, it := range items {
		ok, fork := p.accept(w, it)
		if fork {
			w.Forks++
		}
		if ok {
			r.Stored++
		} else {
			r.Refused++
		}
	}
}
