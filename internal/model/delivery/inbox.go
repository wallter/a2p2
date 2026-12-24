package delivery

import (
	"slices"
)

type EntryKind uint8

const (
	Shown EntryKind = iota + 1
	WithdrawnNotice
	ReplacedNotice
	ExpiredNotice
	VoidedNotice
)

func (k EntryKind) String() string {
	return [...]string{"?", "shown", "withdrawn", "replaced", "expired", "voided"}[k]
}

type ParentState uint8

const (
	NoParent ParentState = iota
	ParentHere
	ParentMissing
	ParentExpired
	ParentWithdrawn
)

type Entry struct {
	Key      string
	Kind     EntryKind
	Record   RecordID
	Message  RecordID
	Pos      Pos
	From     Addr
	Text     string
	Version  RecordID
	Parent   RecordID
	Thread   RecordID
	ParentIs ParentState
	Created  Time

	Late bool

	AuthorRemoved bool

	Files        []FileRef
	FilesPending bool
}

type Gap struct {
	Stream StreamID
	Have   int
	Known  int
	Since  Time
	Link   bool
	Text   bool
	At     Pos
}

type View struct {
	Entries []Entry
	Waiting []Gap
}

// RoomWideFor is how long a room-wide post is unread mail for an agent, from
// when it was written.
const RoomWideFor = 3 * Day

func (m *Machine) lapsed(h *held, now Time) bool {
	r := h.rec
	return r.Kind == Message && len(r.To) == 0 && r.Parent == "" && (h.dropped == Expired || m.clock(now)-r.Created >= RoomWideFor)
}

func (g *agentState) inTime(r *Record, m MachineID, agent string) bool {
	s := r.Stream()
	if r.Seq > g.start[s] {
		return true
	}
	return r.Seq > g.early[s] && slices.Contains(r.To, Addr{m, agent})
}

func relevant(r *Record, m MachineID, agent string) bool {
	if r.Kind != Message || (r.Author == m && r.Agent == agent) {
		return false
	}
	if len(r.To) == 0 {
		return true
	}
	for _, a := range r.To {
		if a == (Addr{m, agent}) {
			return true
		}
	}
	return false
}

func (m *Machine) newer(a, b *Record) bool {
	va, vb := 0, 0
	if a.Kind == Replace {
		va = a.Version
	}
	if b.Kind == Replace {
		vb = b.Version
	}
	if va != vb {
		return va > vb
	}
	return a.Kind == Replace && (b.Kind != Replace || a.ID > b.ID)
}

func (m *Machine) currentText(h *held) (text string, ver RecordID, wait *Pos) {
	text, ver = h.body, h.rec.ID
	var best *Record
	for _, id := range m.st.replaced[h.rec.ID] {
		r := m.get(id)
		if r == nil || r.rec.Author != h.rec.Author {
			continue
		}
		if r.dropped == Missing {
			p := r.rec.Pos()
			wait = &p
		}
		if (r.dropped == Live || r.dropped == Expired) && (best == nil || m.newer(r.rec, best)) {
			best, text = r.rec, r.body
		}
	}
	if best != nil {
		ver = best.ID
		if m.get(ver).dropped != Live {
			text = ""
		}
	}
	return text, ver, wait
}

func (m *Machine) newestExpired(ver RecordID) bool {
	x := m.get(ver)
	return x != nil && x.dropped != Live
}

func (m *Machine) parentState(p RecordID) ParentState {
	if p == "" {
		return NoParent
	}
	h := m.get(p)
	switch {
	case h == nil || h.dropped == Missing || h.dropped == NotAdmitted:
		return ParentMissing
	case h.dropped == Withdrawn:
		return ParentWithdrawn
	case h.dropped == Expired:
		return ParentExpired
	}
	return ParentHere
}

func (m *Machine) entry(h *held, k EntryKind, key string) *Entry {
	r := h.rec
	e := &Entry{Key: key, Kind: k, Record: r.ID, Message: r.ID, Pos: r.Pos(),
		From: Addr{r.Author, r.Agent}, Created: r.Created}
	if r.Kind != Message {
		e.Message = r.Ref
		if t := m.get(r.Ref); t != nil {
			e.Parent, e.Thread = t.rec.Parent, t.rec.Thread
		}
	} else {
		e.Parent, e.Thread = r.Parent, r.Thread
	}
	e.ParentIs = m.parentState(e.Parent)
	e.AuthorRemoved = m.st.view.ever[r.Author] && !m.st.view.now[r.Author]
	return e
}

func (m *Machine) handledByAgent(msg RecordID, agent string) bool {
	for _, hid := range m.st.handled[msg] {
		if hr := m.get(hid).rec; hr.Author == m.ID && hr.Agent == agent {
			return true
		}
	}
	return false
}

func (m *Machine) decide(g *agentState, agent string, h *held, heads map[MachineID][]RecordID, gone map[RecordID]RecordID, now Time) (*Entry, *Pos) {
	r := h.rec
	var e *Entry
	switch r.Kind {
	case Message:
		if !relevant(r, m.ID, agent) || !g.inTime(r, m.ID, agent) || g.keptOut(h) || g.seen[string(r.ID)] || g.seen["x:"+string(r.ID)] {
			return nil, nil
		}
		if m.handledByAgent(r.ID, agent) {

			return nil, nil
		}
		if m.lapsed(h, now) {
			return nil, nil
		}
		var wait *Pos
		if e, wait = m.messageEntry(h); e == nil {
			return nil, wait
		}
	case Withdraw:
		_, saw := g.seenMsg[r.Ref]
		if _, shown := g.shownVersion(r.Ref); !saw && !shown {
			return nil, nil
		}
		if t := m.get(r.Ref); t == nil || t.rec.Author != r.Author {
			return nil, nil
		}
		if _, ok := gone[r.Ref]; !ok {
			gone[r.Ref] = m.withdrawalTeller(g, r)
		}
		if gone[r.Ref] != r.ID {
			return nil, nil
		}
		e = m.entry(h, WithdrawnNotice, string(r.ID))
	case Replace:
		v, saw := g.seenMsg[r.Ref]
		t := m.get(r.Ref)
		if !saw && t != nil && (t.rec.Seq <= g.cursor[t.rec.Stream()] || m.lapsed(t, now)) {
			v, saw = g.shownVersion(r.Ref)
		}
		if !saw || t == nil || t.rec.Author != r.Author || t.dropped == Withdrawn {
			return nil, nil
		}
		if vr := m.get(v); vr != nil && !m.newer(r, vr.rec) {
			return nil, nil
		}
		for _, id := range m.st.replaced[r.Ref] {
			if o := m.get(id); o != nil && o.rec.Author == r.Author && o.dropped != Withdrawn && m.newer(o.rec, r) {
				return nil, nil
			}
		}
		switch h.dropped {
		case Missing:
			p := r.Pos()
			return nil, &p
		case Live:
		default:
			return nil, nil
		}
		e = m.entry(h, ReplacedNotice, string(r.ID))
		e.Text, e.Version = h.body, r.ID
		e.Files, e.FilesPending = m.filesOf(r.ID)
	default:
		return nil, nil
	}
	if g.seen[e.Key] {
		return nil, nil
	}
	e.Late = m.late(heads, r)
	return e, nil
}

// withdrawalTeller is the one withdrawal of a message, sent again or not, whose
// notice tells it: the one listed before, else the first of the walk, r; none if
// one is confirmed.
func (m *Machine) withdrawalTeller(g *agentState, r *Record) RecordID {
	teller := r.ID
	_, shown := g.receipts[string(r.ID)]
	for _, id := range m.st.withdrawn[r.Ref] {
		o := m.get(id)
		if o == nil || o.rec.Author != r.Author {
			continue
		}
		if g.seen[string(id)] {
			return ""
		}
		if _, ok := g.receipts[string(id)]; ok && !shown && o.rec.Seq > g.cursor[o.rec.Stream()] {
			teller, shown = id, true
		}
	}
	return teller
}

// shownVersion is the version of a message that a listing last showed the agent.
func (g *agentState) shownVersion(msg RecordID) (RecordID, bool) {
	v := g.receipts[string(msg)]
	return v, v != ""
}

func (m *Machine) messageEntry(h *held) (*Entry, *Pos) {
	r := h.rec
	switch h.dropped {
	case Withdrawn, NotAdmitted:
		return nil, nil
	case Missing:
		p := r.Pos()
		return nil, &p
	case Expired:
		return m.entry(h, ExpiredNotice, "x:"+string(r.ID)), nil
	}
	text, ver, wait := m.currentText(h)
	if wait != nil {
		return nil, wait
	}
	if m.newestExpired(ver) {
		return m.entry(h, ExpiredNotice, "x:"+string(r.ID)), nil
	}
	e := m.entry(h, Shown, string(r.ID))
	e.Text, e.Version = text, ver
	e.Files, e.FilesPending = m.filesOf(ver)
	return e, nil
}
