package delivery

import (
	"sort"
)

func (w *World) write(m *Machine, r *Record, body string) *Record {
	var links []Link
	if now := m.clock(w.Now); m.epoch != 0 && (m.last.Created > now+Day || m.parted && !m.ownAhead(now)) {
		m.epoch = 0 // its clock was ahead: what followed would wait with it, or can be linked now
	}
	if m.epoch == 0 {

		w.nextEpoch++
		m.epoch, m.seq, m.last = (w.nextEpoch*2654435761)%4294967291, 0, nil
		links, m.parted = m.startLinks(m.clock(w.Now))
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
