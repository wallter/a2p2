package delivery

// Push: the answer to a waiting pull carries the records that came since the wait began. Correctness
// never rests on it: what a push misses, or the puller refuses, the next ordinary pull brings.

// waiting is a pull that server holds for puller.
type waiting struct {
	puller, server MachineID
	have           Summary
	takes          map[MachineID]bool
	gen            int
	// plain: the server cannot tell what the puller lacks, so it answers with what it holds and pushes nothing.
	plain bool
}

// needsNothing is what a server remembers of a puller: with the summary puller it needed nothing of what server says.
type needsNothing struct{ puller, server Summary }

// lookedAt is what a puller remembers of its last pull if that changed nothing: it may say so for lookedFor.
type lookedAt struct {
	needsNothing
	at Time
}

const lookedFor = Hour

type PushResult struct {
	PullResult
	Pushed []RecordID
	// Closed: the puller holds what the server holds, so no ordinary pull follows.
	Closed bool
	// Plain: the answer carries no records: the membership changed while the pull waited, the server had no base to
	// push from, or nothing that the puller may have came since. What the puller lacks comes by an ordinary pull.
	Plain bool
}

// Wait opens a waiting pull. The server knows what the puller lacks only if the puller needs nothing now, since both
// hold the same or the puller looked at just this state and it changed nothing, or if it holds all of the last push.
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
	have, own, pair := p.summary(), s.summary(), [2]MachineID{puller, server}
	x := &waiting{puller: puller, server: server, have: have, takes: p.takes(), gen: len(s.st.view.applied)}
	l, looked := w.looked[pair]
	looked = looked && w.Now >= l.at && w.Now < l.at+lookedFor && sameSummary(l.puller, have) && sameSummary(l.server, own)
	if looked || sameSummary(have, own) {
		w.needsNothing(pair, have, own)
	}
	k, ok := w.pushed[pair]
	x.plain = !ok || !sameSummary(k.puller, have)
	if !x.plain && sameSummary(have, k.server) {
		s.observe(p.ID, have, x.takes, w.Now, w.Tick)
	}
	return x, nil
}

func (w *World) needsNothing(pair [2]MachineID, puller, server Summary) {
	if w.pushed == nil {
		w.pushed = map[[2]MachineID]needsNothing{}
	}
	w.pushed[pair] = needsNothing{puller, server}
}

// lookedOver notes a whole pull that changed nothing, and forgets the last such pull after any other.
func (w *World) lookedOver(x *exchange) {
	pair := [2]MachineID{x.puller, x.server}
	delete(w.looked, pair)
	r := x.res
	if x.opt.Limit > 0 || x.opt.NoText || x.opt.DetailAuthors != nil || r.Stored+r.Refused+r.OfferStored > 0 {
		return
	}
	if w.looked == nil {
		w.looked = map[[2]MachineID]lookedAt{}
	}
	w.looked[pair] = lookedAt{needsNothing{x.req, x.own}, w.Now}
}

// forgetPushes: what Wait goes by is only in memory.
func (w *World) forgetPushes(id MachineID) {
	for pair := range w.pushed {
		if pair[1] == id {
			delete(w.pushed, pair)
		}
	}
	for pair := range w.looked {
		if pair[0] == id {
			delete(w.looked, pair)
		}
	}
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
	pair, sum := [2]MachineID{x.puller, x.server}, s.summary()
	k, ok := w.pushed[pair]
	if x.plain || !ok || !sameSummary(k.puller, x.have) || len(s.st.view.applied) != x.gen {
		res.Plain = true
		return res, nil
	}
	items := w.page(s, p.ID, k.server, x.takes)
	if len(items) == 0 {
		// What the puller holds now, not what it said: it may have been restored since. (The daemon's pull dies with it.)
		res.Closed = sameSummary(p.summary(), sum)
		res.Plain = !res.Closed
		return res, nil
	}
	w.needsNothing(pair, sum, sum)
	if w.tamperPage != nil {
		items = w.tamperPage(s.ID, items)
	}
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	res.Sent = len(items)
	for _, it := range items {
		res.Pushed = append(res.Pushed, it.rec.ID)
		if it.carriesText() {
			res.TextTo = append(res.TextTo, it.rec.ID)
		}
	}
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
