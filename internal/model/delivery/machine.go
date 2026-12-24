package delivery

import "sort"

type Reason uint8

const (
	Live Reason = iota
	Expired
	Withdrawn
	NotAdmitted
	Missing
)

func (r Reason) String() string {
	return [...]string{"live", "expired", "withdrawn", "not-admitted", "missing"}[r]
}

type held struct {
	rec     *Record
	body    string
	dropped Reason
	order   int
}

type wire struct {
	rec     *Record
	body    string
	hasBody bool
}

type StreamHave struct {
	Contig int
	NoBody []int
	Want   []int
}

type Summary map[StreamID]StreamHave

func (s Summary) HoldsBody(p Pos) bool {
	h, ok := s[p.Stream]
	if !ok || p.Seq < 1 || p.Seq > h.Contig {
		return false
	}
	for _, n := range h.NoBody {
		if n == p.Seq {
			return false
		}
	}
	return true
}

type known struct {
	Seq  int
	At   Time
	From MachineID
}

type reportTime struct {
	At   Time
	Tick int
}

type observation struct {
	reportTime
	earlier map[MachineID]reportTime
	Have    Summary
	Authors map[MachineID]bool
}

func (o observation) when(author MachineID) reportTime {
	if t, ok := o.earlier[author]; ok {
		return t
	}
	return o.reportTime
}

type agentState struct {
	start map[StreamID]int

	early   map[StreamID]int
	cursor  map[StreamID]int
	seen    map[string]bool
	seenMsg map[RecordID]RecordID

	heads map[MachineID][]RecordID
	told  []RecordID

	level Level
	skip  map[RecordID]bool

	receipts map[string]RecordID

	shown map[RecordID]bool

	shownVer map[RecordID]bool
}

func newAgent(start map[StreamID]int) *agentState {
	return &agentState{
		start:    copyInts(start),
		early:    copyInts(start),
		cursor:   copyInts(start),
		seen:     map[string]bool{},
		seenMsg:  map[RecordID]RecordID{},
		heads:    map[MachineID][]RecordID{},
		skip:     map[RecordID]bool{},
		shown:    map[RecordID]bool{},
		shownVer: map[RecordID]bool{},
		receipts: map[string]RecordID{},
	}
}

func (a *agentState) clone() *agentState {
	b := *a
	b.start, b.early, b.cursor = copyInts(a.start), copyInts(a.early), copyInts(a.cursor)
	b.seen = make(map[string]bool, len(a.seen))
	for k, v := range a.seen {
		b.seen[k] = v
	}
	b.seenMsg = make(map[RecordID]RecordID, len(a.seenMsg))
	for k, v := range a.seenMsg {
		b.seenMsg[k] = v
	}
	b.heads = copyHeads(a.heads)
	b.told = append([]RecordID(nil), a.told...)
	b.skip = make(map[RecordID]bool, len(a.skip))
	for k, v := range a.skip {
		b.skip[k] = v
	}
	b.receipts = make(map[string]RecordID, len(a.receipts))
	for k, v := range a.receipts {
		b.receipts[k] = v
	}
	b.shown = make(map[RecordID]bool, len(a.shown))
	for k, v := range a.shown {
		b.shown[k] = v
	}
	b.shownVer = make(map[RecordID]bool, len(a.shownVer))
	for k, v := range a.shownVer {
		b.shownVer[k] = v
	}
	return &b
}

type store struct {
	recs      map[RecordID]*held
	at        map[StreamID]map[int]RecordID
	contig    map[StreamID]int
	adm       Admission
	withdrawn map[RecordID][]RecordID
	replaced  map[RecordID][]RecordID
	handled   map[RecordID][]RecordID
	children  map[RecordID][]RecordID
	agents    map[string]*agentState
	known     map[StreamID]known
	obs       map[MachineID]observation
	view      view
	files     *fileState
	stored    int
}

func newStore() *store {
	return &store{
		recs:      map[RecordID]*held{},
		at:        map[StreamID]map[int]RecordID{},
		contig:    map[StreamID]int{},
		withdrawn: map[RecordID][]RecordID{},
		replaced:  map[RecordID][]RecordID{},
		handled:   map[RecordID][]RecordID{},
		children:  map[RecordID][]RecordID{},
		agents:    map[string]*agentState{},
		known:     map[StreamID]known{},
		obs:       map[MachineID]observation{},
		view:      newView(),
		files:     newFileState(),
	}
}

func (s *store) clone() *store {
	c := newStore()
	for k, v := range s.recs {
		h := *v
		c.recs[k] = &h
	}
	for k, v := range s.at {
		m := make(map[int]RecordID, len(v))
		for n, id := range v {
			m[n] = id
		}
		c.at[k] = m
	}
	c.contig = copyInts(s.contig)
	c.adm = s.adm
	c.stored = s.stored
	c.view = s.view.clone()
	c.files = s.files.clone()
	c.withdrawn = copyLists(s.withdrawn)
	c.replaced = copyLists(s.replaced)
	c.handled = copyLists(s.handled)
	c.children = copyLists(s.children)
	for k, v := range s.agents {
		c.agents[k] = v.clone()
	}
	for k, v := range s.known {
		c.known[k] = v
	}
	for k, v := range s.obs {
		c.obs[k] = v
	}
	return c
}

func copyInts(m map[StreamID]int) map[StreamID]int {
	c := make(map[StreamID]int, len(m))
	for k, v := range m {
		c[k] = v
	}
	return c
}

func copyHeads(m map[MachineID][]RecordID) map[MachineID][]RecordID {
	c := make(map[MachineID][]RecordID, len(m))
	for k, v := range m {
		c[k] = append([]RecordID(nil), v...)
	}
	return c
}

func copyLists(m map[RecordID][]RecordID) map[RecordID][]RecordID {
	c := make(map[RecordID][]RecordID, len(m))
	for k, v := range m {
		c[k] = append([]RecordID(nil), v...)
	}
	return c
}

type Machine struct {
	ID     MachineID
	key    string
	Skew   Time
	Awake  bool
	Gone   bool
	agents []string

	st *store

	headFile *Pos

	epoch uint64
	seq   int
	last  *Record

	NoInbound bool

	withhold map[RecordID]bool
}

func (m *Machine) clone() *Machine {
	c := *m
	c.agents = append([]string(nil), m.agents...)
	c.st = m.st.clone()
	c.withhold = map[RecordID]bool{}
	for k, v := range m.withhold {
		c.withhold[k] = v
	}
	return &c
}

func (m *Machine) clock(now Time) Time { return now + m.Skew }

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

// carriesText: a made-up text is not the author's, and handing it over tells nobody anything.
func (it wire) carriesText() bool { return it.hasBody && hashBody(it.body) == it.rec.BodyHash }

func (w *World) page(srv *Machine, puller MachineID, req Summary, takes map[MachineID]bool) []wire {
	adm := srv.st.view.adm[puller]
	var streams []StreamID
	for s := range srv.st.contig {
		if takes == nil || takes[s.Author] {
			streams = append(streams, s)
		}
	}
	sort.Slice(streams, func(i, j int) bool { return streams[i].less(streams[j]) })
	mk := func(h *held) wire {
		it := wire{rec: h.rec}
		if h.dropped == Live && mayRead(adm, h.rec) {
			it.body, it.hasBody = h.body, true
		}
		if w.tamper != nil {
			it = w.tamper(srv.ID, it)
		}
		return it
	}
	var out []wire
	for _, s := range streams {
		for _, n := range req[s].Want {
			if h := srv.at(Pos{s, n}); h != nil && h.dropped == Live && !srv.withhold[h.rec.ID] && mayRead(adm, h.rec) {
				out = append(out, mk(h))
			}
		}
	}
	per := map[StreamID][]wire{}
	inPage := map[RecordID]bool{}
	for _, s := range streams {
		for n := req[s].Contig + 1; n <= srv.st.contig[s]; n++ {
			id := srv.st.at[s][n]
			if srv.withhold[id] {
				break
			}
			per[s] = append(per[s], mk(srv.st.recs[id]))
			inPage[id] = true
		}
	}

	idx := map[StreamID]int{}
	emitted := map[RecordID]bool{}
	for progress := true; progress; {
		progress = false
		for _, s := range streams {
			for idx[s] < len(per[s]) {
				it := per[s][idx[s]]
				ready := true
				for _, l := range it.rec.Links {
					if !emitted[l.ID] && (inPage[l.ID] || l.At.Seq > req[l.At.Stream].Contig) {
						ready = false
					}
				}
				if !ready {
					break
				}
				out = append(out, it)
				emitted[it.rec.ID] = true
				idx[s]++
				progress = true
			}
		}
	}
	return out
}
