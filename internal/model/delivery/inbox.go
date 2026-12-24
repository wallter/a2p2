package delivery

import (
	"slices"
	"sort"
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

func (m *Machine) streams() []StreamID {
	var out []StreamID
	for s := range m.st.contig {
		out = append(out, s)
	}
	began := func(s StreamID) Time { return m.at(Pos{s, 1}).rec.Created }
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Author != b.Author || began(a) == began(b) {
			return a.less(b)
		}
		return began(a) < began(b)
	})
	return out
}

func (m *Machine) late(heads map[MachineID][]RecordID, r *Record) bool {
	for _, id := range heads[r.Author] {
		if h := m.get(id); h != nil && !m.descends(r, h.rec) {
			return true
		}
	}
	return false
}

func (m *Machine) addHead(heads map[MachineID][]RecordID, r *Record) {
	var keep []RecordID
	for _, id := range heads[r.Author] {
		if h := m.get(id); h != nil && !m.descends(r, h.rec) && !m.descends(h.rec, r) {
			keep = append(keep, id)
		} else if h != nil && m.descends(h.rec, r) {
			return
		}
	}
	heads[r.Author] = append(keep, r.ID)
}

func (m *Machine) walk(g *agentState, agent string, advance bool, now Time) ([]Entry, map[StreamID]int, []Gap) {
	pos := copyInts(g.cursor)
	gone := map[RecordID]RecordID{} // the withdrawal that tells each message's end
	heads := copyHeads(g.heads)
	var entries []Entry
	wait := map[StreamID]Gap{}
	streams := m.streams()
	for progress := true; progress; {
		progress = false
		for _, s := range streams {
			for {
				n := pos[s] + 1
				h := m.at(Pos{s, n})
				if h == nil {
					break
				}
				r := h.rec
				linked := true
				for _, l := range r.Links {
					if pos[l.At.Stream] < l.At.Seq {
						linked = false
					}
				}
				if !linked {
					wait[s] = Gap{Stream: s, Have: m.contigOf(s), Known: m.contigOf(s), Link: true}
					break
				}
				e, block := m.decide(g, agent, h, heads, gone, now)
				if block != nil {
					wait[s] = Gap{Stream: s, Have: m.contigOf(s), Known: m.contigOf(s), Text: true, At: *block}
					break
				}
				delete(wait, s)
				if e != nil {
					if advance {
						break
					}
					entries = append(entries, *e)
					m.addHead(heads, r)
				}
				pos[s] = n
				progress = true
			}
		}
	}
	var gaps []Gap
	for s, k := range m.st.known {
		if c := m.contigOf(s); k.Seq > c {
			gaps = append(gaps, Gap{Stream: s, Have: c, Known: k.Seq, Since: k.At})
		}
	}
	for _, g := range wait {
		gaps = append(gaps, g)
	}
	sort.Slice(gaps, func(i, j int) bool { return gaps[i].Stream.less(gaps[j].Stream) })
	return entries, pos, gaps
}

func (w *World) Inbox(id MachineID, agent string) (View, error) {
	m, err := w.awake(id)
	if err != nil {
		return View{}, err
	}
	g := m.st.agents[agent]
	if g == nil {
		return View{}, ErrNoMachine
	}
	var es []Entry
	for _, id := range g.told {
		if k := "v:" + string(id); !g.seen[k] {
			es = append(es, Entry{Key: k, Kind: VoidedNotice, Record: id, Message: id})
		}
	}
	e, _, gaps := m.walk(g, agent, false, w.Now)
	return View{Entries: append(es, e...), Waiting: gaps}, nil
}

func (w *World) List(id MachineID, agent string) (View, error) {
	v, err := w.Inbox(id, agent)
	if err != nil {
		return v, err
	}
	return v, w.Listed(id, agent, v.Entries)
}

func (w *World) Listed(id MachineID, agent string, es []Entry) error {
	m, err := w.awake(id)
	if err != nil {
		return err
	}
	g := m.st.agents[agent]
	if g == nil {
		return ErrNoMachine
	}
	es = slices.DeleteFunc(slices.Clone(es), func(e Entry) bool { // a change of it may be passed too
		return e.Kind == Shown && e.Pos.Seq <= g.cursor[e.Pos.Stream]
	})
	for _, e := range es {
		g.receipts[e.Key] = e.Version
	}
	g.noteShown(es)
	return nil
}

func (g *agentState) noteShown(es []Entry) {
	for _, e := range es {
		if e.Kind == Shown || e.Kind == ReplacedNotice {
			g.shown[e.Message] = true
			g.shownVer[e.Version] = true
		}
	}
}

func (w *World) Seen(id MachineID, agent string, entries []Entry) error {
	_, err := w.Confirm(id, agent, entries)
	return err
}

func (w *World) Confirm(id MachineID, agent string, entries []Entry) ([]bool, error) {
	m, err := w.awake(id)
	if err != nil {
		return nil, err
	}
	g := m.st.agents[agent]
	if g == nil {
		return nil, ErrNoMachine
	}
	v, err := w.Inbox(id, agent)
	if err != nil {
		return nil, err
	}
	now := v.Entries
	for _, e := range entries { // a message as it was shown, whatever became of it
		if h := m.get(e.Message); h != nil && e.Kind == Shown && h.dropped != NotAdmitted && m.unconfirmed(g, agent, h.rec) {
			x := m.entry(h, Shown, e.Key)
			x.Version = e.Version
			now = append(now, *x)
		}
	}
	ok := make([]bool, len(entries))
	var accept []Entry
	for i, e := range entries {
		if v, listed := g.receipts[e.Key]; !listed || v != e.Version {
			continue
		}
		for _, x := range now {
			if x.Key == e.Key && x.Version == e.Version {
				ok[i] = true
				accept = append(accept, x)
				break
			}
		}
	}
	for _, e := range accept {
		g.seen[e.Key] = true
		switch e.Kind {
		case Shown:
			g.seenMsg[e.Record] = e.Version
		case ReplacedNotice:
			g.seenMsg[e.Message] = e.Record
		}
		if r := m.get(e.Record); r != nil {
			m.addHead(g.heads, r.rec)
		}
	}
	_, pos, _ := m.walk(g, agent, true, w.Now)
	g.cursor = pos
	return ok, nil
}

func (w *World) Showed(id MachineID, agent string, es []Entry) error {
	m, err := w.awake(id)
	if err != nil {
		return err
	}
	g := m.st.agents[agent]
	if g == nil {
		return ErrNoMachine
	}
	g.noteShown(es)
	return nil
}

type Report struct {
	Machine MachineID
	At      Time
	Member  bool
}

type Handler struct {
	Addr Addr
	At   Time
}

type Status struct {
	Saved   bool
	Dropped Reason

	Copies  []Report
	Handled []Handler
}

func (w *World) Status(id MachineID, rid RecordID) Status {
	m := w.machines[id]
	m.prune(w.Now)
	h := m.get(rid)
	if h == nil {
		return Status{}
	}
	st := Status{Saved: true, Dropped: h.dropped}
	p := h.rec.Pos()
	var peers []MachineID
	for o := range m.st.obs {
		peers = append(peers, o)
	}
	sort.Slice(peers, func(i, j int) bool { return peers[i] < peers[j] })
	for _, o := range peers {
		if ob := m.st.obs[o]; o != m.ID && ob.Have.HoldsBody(p) {
			st.Copies = append(st.Copies, Report{Machine: o, At: ob.when(p.Stream.Author).At, Member: w.members[o]})
		}
	}
	seen := map[Addr]bool{}
	for _, hid := range m.st.handled[rid] {
		hr := m.get(hid).rec
		a := Addr{hr.Author, hr.Agent}
		if !canHandle(h.rec, hr.Author, hr.Agent) || seen[a] {
			continue
		}
		seen[a] = true
		st.Handled = append(st.Handled, Handler{Addr: a, At: hr.Created})
	}
	sort.Slice(st.Handled, func(i, j int) bool { return st.Handled[i].Addr.String() < st.Handled[j].Addr.String() })
	return st
}

func (m *Machine) threadEntry(h *held) *Entry {
	switch h.dropped {
	case Expired:
		return m.entry(h, ExpiredNotice, "x:"+string(h.rec.ID))
	case Live:
		text, ver, wait := m.currentText(h)
		if wait != nil {
			return nil // an edit is known and its text is not here: the old one is not shown
		}
		if m.newestExpired(ver) {
			return m.entry(h, ExpiredNotice, "x:"+string(h.rec.ID))
		}
		e := m.entry(h, Shown, string(h.rec.ID))
		e.Text, e.Version = text, ver
		e.Files, e.FilesPending = m.filesOf(e.Version)
		return e
	}
	return nil
}

func sortEntries(es []Entry) {
	sort.Slice(es, func(i, j int) bool {
		a, b := es[i], es[j]
		switch {
		case a.Created != b.Created:
			return a.Created < b.Created
		case a.Pos.Stream.Author != b.Pos.Stream.Author:
			return a.Pos.Stream.Author < b.Pos.Stream.Author
		case a.Pos.Seq != b.Pos.Seq:
			return a.Pos.Seq < b.Pos.Seq
		}
		return a.Record < b.Record
	})
}

func (w *World) Thread(id MachineID, root RecordID) []Entry {
	m := w.machines[id]
	m.prune(w.Now)
	var out []Entry
	for _, h := range m.st.recs {
		r := h.rec
		if r.Kind != Message || (r.ID != root && r.Thread != root) {
			continue
		}
		if e := m.threadEntry(h); e != nil {
			out = append(out, *e)
		}
	}
	sortEntries(out)
	return out
}

func (w *World) Branch(id MachineID, under RecordID) []Entry {
	m := w.machines[id]
	m.prune(w.Now)
	var out []Entry
	queue := []RecordID{under}
	done := map[RecordID]bool{}
	for len(queue) > 0 {
		x := queue[0]
		queue = queue[1:]
		if done[x] {
			continue
		}
		done[x] = true
		if h := m.get(x); h != nil {
			if e := m.threadEntry(h); e != nil {
				out = append(out, *e)
			}
		}
		queue = append(queue, m.st.children[x]...)
	}
	sortEntries(out)
	return out
}
