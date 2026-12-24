package delivery

type PullOpt struct {
	Limit         int
	LostReply     bool
	NoText        bool // the server sends only headers, as one that waits for the texts itself
	Offer         bool
	DetailAuthors map[MachineID]bool
}

type PullResult struct {
	Sent, Stored, Refused int
	Offered, OfferStored  int
	TextTo                []RecordID
	TextFrom              []RecordID
}

type exchange struct {
	puller, server MachineID
	opt            PullOpt
	req, own       Summary // what each side held as the page was built
	items          []wire
	res            PullResult
}

func (w *World) Pull(puller, server MachineID, opt PullOpt) (PullResult, error) {
	x, err := w.request(puller, server, opt)
	if err != nil {
		return PullResult{}, err
	}
	return w.release(x)
}

func (w *World) Hold(puller, server MachineID, opt PullOpt) (int, error) {
	x, err := w.request(puller, server, opt)
	if err != nil {
		return 0, err
	}
	w.pending = append(w.pending, x)
	return len(w.pending) - 1, nil
}

func (w *World) Release(h int) (PullResult, error) {
	x := w.pending[h]
	w.pending = append(append([]*exchange(nil), w.pending[:h]...), w.pending[h+1:]...)
	return w.release(x)
}

func (m *Machine) takes() map[MachineID]bool {
	return m.takesAmong(nil)
}

func (m *Machine) takesAmong(authors map[MachineID]bool) map[MachineID]bool {
	t := map[MachineID]bool{}
	for k := range m.st.view.ever {
		if authors == nil || authors[k] {
			t[k] = true
		}
	}
	return t
}

func (w *World) request(puller, server MachineID, opt PullOpt) (*exchange, error) {
	if puller == server {
		return nil, ErrNotAllow
	}
	p, err := w.awake(puller)
	if err != nil {
		return nil, err
	}
	s, err := w.awake(server)
	if err != nil {
		return nil, err
	}
	if s.NoInbound || !p.st.view.now[server] || !s.st.view.now[puller] {
		return nil, ErrNotAllow
	}
	x := &exchange{puller: puller, server: server, opt: opt}
	if ob, seen := p.st.obs[server]; opt.Offer && seen {
		offer := w.page(p, server, ob.Have, ob.Authors)
		if w.tamperPage != nil {
			offer = w.tamperPage(puller, offer)
		}
		if opt.Limit > 0 && len(offer) > opt.Limit {
			offer = offer[:opt.Limit]
		}
		x.res.Offered = len(offer)
		for _, it := range offer {
			if it.carriesText() {
				x.res.TextFrom = append(x.res.TextFrom, it.rec.ID)
			}
			ok, fork := s.accept(w, it)
			if fork {
				w.Forks++
			}
			if ok {
				x.res.OfferStored++
			}
		}
	}
	x.req = p.summary()
	takes := p.takesAmong(opt.DetailAuthors)
	if opt.DetailAuthors != nil {
		s.observePart(p.ID, x.req, takes, w.Now, w.Tick)
	} else {
		s.observe(p.ID, x.req, takes, w.Now, w.Tick)
	}
	x.own = s.summary()
	x.items = w.page(s, p.ID, x.req, takes)
	if w.tamperPage != nil {
		x.items = w.tamperPage(server, x.items)
	}
	if opt.Limit > 0 && len(x.items) > opt.Limit {
		x.items = x.items[:opt.Limit]
	}
	return x, nil
}

func (w *World) release(x *exchange) (PullResult, error) {
	res := x.res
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
	adm := s.st.view.adm[x.puller]
	var items []wire
	for _, it := range x.items {
		if it.hasBody && !mayRead(adm, it.rec) {
			if it.rec.Seq <= x.req[it.rec.Stream()].Contig {
				continue
			}
			it.body, it.hasBody = "", false
		}
		if it.carriesText() {
			res.TextTo = append(res.TextTo, it.rec.ID)
		}
		if x.opt.NoText {
			it.body, it.hasBody = "", false
		}
		items = append(items, it)
	}
	res.Sent = len(items)
	if x.opt.LostReply {
		return res, nil
	}
	if !p.st.view.now[x.server] {
		return res, ErrNotAllow
	}
	resp := s.summary()
	res.take(w, p, items)
	x.res = res
	w.lookedOver(x)
	p.observe(s.ID, resp, s.takes(), w.Now, w.Tick)
	w.exchangeFiles(p, s)
	return res, nil
}
