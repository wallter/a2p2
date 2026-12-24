// INVARIANT: Executable model of the delivery rules; never imported by the daemon. Rules in plain words: FINDINGS.md.
package delivery

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
)

type Admission struct {
	Heads   map[StreamID]int
	History bool
}

type World struct {
	Now       Time
	machines  map[MachineID]*Machine
	order     []MachineID
	members   map[MachineID]bool
	changes   []Change
	pending   []*exchange
	keys      map[MachineID]string
	admission map[MachineID]Admission
	nextEpoch uint64
	nextKey   int

	Forks int

	Tick int

	tamper func(server MachineID, it wire) wire
	// tamperPage changes a whole page or offer on its way.
	tamperPage func(server MachineID, items []wire) []wire

	// By puller and server; see push.go.
	pushed map[[2]MachineID]needsNothing
	looked map[[2]MachineID]lookedAt

	// FutureSlack, when above 0, is how far ahead of its own clock a machine takes a record.
	FutureSlack Time

	localFiles map[MachineID]map[string]string
	proposals  []*proposal
	tamperFile func(server MachineID, hash, data string) string
	anyFiles   bool
	nextSalt   int
	transfers  []Transfer

	continueStreams bool

	persistHeads bool
}

var (
	ErrAsleep    = errors.New("machine is asleep")
	ErrNoMachine = errors.New("no such machine")
	ErrNotHeld   = errors.New("record not held here")
	ErrNotAllow  = errors.New("not allowed")
)

func NewWorld() *World {
	return &World{
		machines:  map[MachineID]*Machine{},
		members:   map[MachineID]bool{},
		keys:      map[MachineID]string{},
		admission: map[MachineID]Admission{},
	}
}

func (w *World) Clone() *World {
	c := *w
	c.machines = make(map[MachineID]*Machine, len(w.machines))
	for k, v := range w.machines {
		c.machines[k] = v.clone()
	}
	c.order = append([]MachineID(nil), w.order...)
	c.changes = append([]Change(nil), w.changes...)
	c.pending = append([]*exchange(nil), w.pending...)
	c.pushed, c.looked = maps.Clone(w.pushed), maps.Clone(w.looked)
	c.members = map[MachineID]bool{}
	for k, v := range w.members {
		c.members[k] = v
	}
	c.keys = map[MachineID]string{}
	for k, v := range w.keys {
		c.keys[k] = v
	}
	c.admission = map[MachineID]Admission{}
	for k, v := range w.admission {
		c.admission[k] = v
	}
	if w.localFiles != nil {
		c.localFiles = map[MachineID]map[string]string{}
		for k, v := range w.localFiles {
			c.localFiles[k] = map[string]string{}
			for p, d := range v {
				c.localFiles[k][p] = d
			}
		}
	}
	c.transfers = append([]Transfer(nil), w.transfers...)
	c.proposals = make([]*proposal, len(w.proposals))
	for i, p := range w.proposals {
		q := *p
		c.proposals[i] = &q
	}
	return &c
}

func (w *World) newMachine(id MachineID, agents []string, adm Admission) *Machine {
	w.nextKey++
	m := &Machine{ID: id, key: fmt.Sprintf("key-%s-%d", id, w.nextKey), Awake: true,
		agents: append([]string(nil), agents...), st: newStore(), withhold: map[RecordID]bool{}}
	m.st.adm = adm
	for _, a := range agents {
		m.st.agents[a] = newAgent(adm.Heads)
	}
	w.machines[id] = m
	w.order = append(w.order, id)
	w.members[id] = true
	w.keys[id] = m.key
	w.admission[id] = adm
	return m
}

func (w *World) AddMachine(id MachineID, agents ...string) *Machine {
	m := w.newMachine(id, agents, Admission{History: true})
	for _, c := range w.changes {
		m.apply(c, w.Now)
	}
	w.tellAll(w.change(Add, id, m.st.adm))
	return m
}

func (w *World) Admit(id MachineID, by MachineID, history bool, agents ...string) (*Machine, error) {
	m, err := w.Grant(id, by, history, agents...)
	if err == nil {
		w.tellAll(w.changes[len(w.changes)-1])
	}
	return m, err
}

const RegisterWindow = 10000

func (w *World) Register(id MachineID, agent string) error {
	m, err := w.awake(id)
	if err != nil {
		return err
	}
	if m.st.agents[agent] != nil {
		return nil
	}
	start := map[StreamID]int{}
	for s, c := range m.st.contig {
		if c > 0 {
			start[s] = c
		}
	}
	g := newAgent(start)
	for _, h := range m.st.recs {
		r := h.rec
		s := r.Stream()
		if h.order > m.st.stored-RegisterWindow && r.Kind == Message && r.Seq <= start[s] && r.Seq-1 < g.early[s] && slices.Contains(r.To, Addr{m.ID, agent}) {
			g.early[s], g.cursor[s] = r.Seq-1, r.Seq-1
		}
	}
	m.st.agents[agent] = g
	return nil
}

func (w *World) Machine(id MachineID) *Machine { return w.machines[id] }

func (w *World) Members() []MachineID {
	var out []MachineID
	for _, id := range w.order {
		if w.members[id] {
			out = append(out, id)
		}
	}
	return out
}

func (w *World) awake(id MachineID) (*Machine, error) {
	m, ok := w.machines[id]
	if !ok || m.Gone {
		return nil, ErrNoMachine
	}
	if !m.Awake {
		return nil, ErrAsleep
	}
	m.prune(w.Now)
	return m, nil
}

func (w *World) Advance(d Time) {
	w.Now += d
	for _, m := range w.machines {
		if m.Awake && !m.Gone {
			m.prune(w.Now)
		}
	}
}

func (w *World) Sleep(id MachineID) {
	if m := w.machines[id]; m != nil {
		m.Awake = false
	}
}

func (w *World) Wake(id MachineID) {
	if m := w.machines[id]; m != nil && !m.Gone {
		m.Awake = true
		m.prune(w.Now)
	}
}

func (w *World) Crash(id MachineID) {
	if m := w.machines[id]; m != nil && !m.Gone {
		m.epoch, m.seq, m.last = 0, 0, nil
		m.Awake = true
		w.forgetPushes(id)
		m.st.files.reconcile()
		m.prune(w.Now)
	}
}

type Snapshot struct {
	st       *store
	headFile *Pos
	at       Time
}

func (w *World) Backup(id MachineID) *Snapshot {
	m := w.machines[id]
	return &Snapshot{st: m.st.clone(), headFile: m.headFile, at: w.Now}
}

func (w *World) restoreWhole(id MachineID, s *Snapshot) {
	w.Restore(id, s)
	w.machines[id].headFile = s.headFile
}

func (w *World) SetSkew(id MachineID, skew Time) {
	m := w.machines[id]
	m.Skew = skew
	if m.Awake && !m.Gone {
		m.prune(w.Now)
	}
}

func (w *World) Restore(id MachineID, s *Snapshot) {
	m := w.machines[id]
	m.st = s.st.clone()
	w.forgetPushes(id)
	m.st.files.reconcile()
	m.epoch, m.seq, m.last = 0, 0, nil
	m.Awake = true
	m.prune(w.Now)
}

func (w *World) DiskLost(id MachineID) MachineID {
	m := w.machines[id]
	m.Gone, m.Awake = true, false
	delete(w.members, id)
	w.tellAll(w.change(Remove, id, Admission{}))
	nid := id + "'"
	for w.machines[nid] != nil {
		nid += "'"
	}
	var by MachineID
	for _, o := range w.Members() {
		by = o
		break
	}
	if by == "" {
		w.AddMachine(nid, m.agents...)
	} else if _, err := w.Admit(nid, by, true, m.agents...); err != nil {
		panic(err)
	}
	w.machines[nid].Skew = m.Skew
	return nid
}

func (w *World) Withhold(server MachineID, id RecordID) { w.machines[server].withhold[id] = true }

func (w *World) Observed(m, peer MachineID) bool {
	_, ok := w.machines[m].st.obs[peer]
	return ok
}

func (w *World) write(m *Machine, r *Record, body string) *Record {
	var links []Link
	if m.epoch == 0 {

		w.nextEpoch++
		m.epoch, m.seq, m.last = (w.nextEpoch*2654435761)%4294967291, 0, nil
		links = m.ownHeads()
		cont := w.continueStreams && len(links) > 0
		if w.persistHeads && len(links) == 1 && m.headFile != nil {
			cont = *m.headFile == links[0].At
		}
		if cont {
			m.last = m.get(links[0].ID).rec
			m.epoch, m.seq = m.last.Epoch, m.last.Seq
		}
	}
	m.seq++
	r.Author, r.Epoch, r.Seq = m.ID, m.epoch, m.seq
	if r.Seq > 1 {
		r.Prev = m.last.ID
	} else {
		r.Links = links
	}
	r.Created = m.clock(w.Now)
	r.BodyHash = hashBody(body)
	r.ID = r.computeID()
	r.Sig = sign(m.key, r.ID)
	m.insert(r, body, true, w.Now)
	m.last = r
	p := r.Pos()
	m.headFile = &p
	return r
}

type Msg struct {
	Body string

	To         []Addr
	Everyone   bool
	Parent     RecordID
	AskHandled bool
}

func (w *World) Send(id MachineID, agent string, msg Msg) (RecordID, error) {
	return w.send(id, agent, msg, "")
}

func (w *World) send(id MachineID, agent string, msg Msg, manifest string) (RecordID, error) {
	m, err := w.awake(id)
	if err != nil {
		return "", err
	}
	if msg.Body == "" || (msg.Everyone && len(msg.To) > 0) {
		return "", ErrNotAllow
	}
	r := &Record{Kind: Message, Agent: agent, AskHandled: msg.AskHandled, Manifest: manifest}
	if !msg.Everyone {
		r.To = append([]Addr(nil), msg.To...)
	}
	if msg.Parent != "" {
		p := m.get(msg.Parent)
		if p == nil || p.rec.Kind != Message {
			return "", ErrNotHeld
		}
		if canHandle(p.rec, m.ID, agent) && !answersShown(m, m.st.agents[agent], p) {
			return "", ErrNotAllow
		}
		r.Parent, r.Thread = p.rec.ID, p.rec.Thread
		if r.Thread == "" {
			r.Thread = p.rec.ID
		}
		if len(msg.To) == 0 && !msg.Everyone {
			r.To = []Addr{{p.rec.Author, p.rec.Agent}}
		}
	}
	sort.Slice(r.To, func(i, j int) bool { return r.To[i].String() < r.To[j].String() })
	if msg.Parent != "" {
		if err := w.answered(m, agent, m.get(msg.Parent)); err != nil {
			return "", err
		}
	}
	return w.write(m, r, msg.Body).ID, nil
}

// answered confirms the message t for the agent that replies to it, if t is
// mail for the agent and any view showed the agent its current version.
func (w *World) answered(m *Machine, agent string, t *held) error {
	g := m.st.agents[agent]
	if g == nil || !relevant(t.rec, m.ID, agent) {
		return nil
	}
	_, confirmed := g.seenMsg[t.rec.ID]
	_, ver, wait := m.currentText(t)
	if t.dropped != Live && (t.dropped != Expired || !confirmed) || wait != nil || m.newestExpired(ver) || !shownVersion(g, t.rec.ID, m.get(ver)) {
		return nil
	}
	e := Entry{Key: string(t.rec.ID), Kind: Shown, Record: t.rec.ID, Message: t.rec.ID, Version: ver}
	if confirmed {
		e.Key, e.Kind, e.Record = string(ver), ReplacedNotice, ver
	}
	if g.seen[e.Key] {
		return nil
	}
	listed, had := g.receipts[e.Key]
	g.receipts[e.Key] = ver
	ok, err := w.Confirm(m.ID, agent, []Entry{e})
	if err == nil && !ok[0] {
		if delete(g.receipts, e.Key); had {
			g.receipts[e.Key] = listed
		}
	}
	return err
}

func canHandle(msg *Record, m MachineID, agent string) bool {
	if msg.Kind != Message {
		return false
	}
	if len(msg.To) == 0 {
		return msg.AskHandled && !(msg.Author == m && msg.Agent == agent)
	}
	for _, a := range msg.To {
		if a == (Addr{m, agent}) {
			return true
		}
	}
	return false
}

func (w *World) Handle(id MachineID, agent string, ref RecordID) (RecordID, error) {
	m, err := w.awake(id)
	if err != nil {
		return "", err
	}
	t := m.get(ref)
	if t == nil {
		return "", ErrNotHeld
	}
	if !canHandle(t.rec, m.ID, agent) {
		return "", ErrNotAllow
	}
	for _, h := range m.st.handled[ref] {
		if r := m.get(h).rec; r.Author == m.ID && r.Agent == agent {
			return r.ID, nil
		}
	}
	g := m.st.agents[agent]
	if g == nil || !g.seen[string(ref)] && !g.shown[ref] {
		return "", ErrNotAllow
	}
	_, confirmed := g.seenMsg[ref]
	if t.dropped == Live || (t.dropped == Expired && confirmed) {

		if !shownNow(m, g, t) {
			return "", ErrNotAllow
		}
	}
	return w.write(m, &Record{Kind: Handled, Agent: agent, Ref: ref}, "").ID, nil
}

func shownNow(m *Machine, g *agentState, t *held) bool {
	_, ver, wait := m.currentText(t)
	switch {
	case wait != nil:
		return false
	case m.newestExpired(ver):
		return true
	}
	return shownVersion(g, t.rec.ID, m.get(ver))
}

func answersShown(m *Machine, g *agentState, t *held) bool {
	if g == nil || !g.seen[string(t.rec.ID)] && !g.shown[t.rec.ID] {
		return true
	}
	_, confirmed := g.seenMsg[t.rec.ID]
	if t.dropped == Live || (t.dropped == Expired && confirmed) {
		return shownNow(m, g, t)
	}
	return true
}

func (w *World) Withdraw(id MachineID, agent string, ref RecordID) (RecordID, error) {
	return w.amend(id, agent, ref, Withdraw, "", "")
}

func (w *World) Replace(id MachineID, agent string, ref RecordID, text string) (RecordID, error) {
	return w.amend(id, agent, ref, Replace, text, "")
}

func (w *World) amend(id MachineID, agent string, ref RecordID, k Kind, body, manifest string) (RecordID, error) {
	m, err := w.awake(id)
	if err != nil {
		return "", err
	}
	t := m.get(ref)
	if t == nil {
		return "", ErrNotHeld
	}
	if t.rec.Author != m.ID || t.rec.Kind != Message {
		return "", ErrNotAllow
	}
	if k == Replace && body == "" {
		return "", ErrNotAllow
	}
	r := &Record{Kind: k, Agent: agent, Ref: ref}
	if k == Replace {

		for _, id := range m.st.replaced[ref] {
			if x := m.get(id).rec; x.Author == m.ID && x.Version > r.Version {
				r.Version = x.Version
			}
		}
		r.Version++
		r.Manifest = manifest
	}
	return w.write(m, r, body).ID, nil
}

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
