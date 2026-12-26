package delivery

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
	// parted: the open stream leaves out own records dated far ahead.
	parted bool
	seq    int
	last   *Record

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
