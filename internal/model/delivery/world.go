// INVARIANT: Executable model of the delivery rules; never imported by the daemon. Rules in plain words: FINDINGS.md.
package delivery

import (
	"errors"
	"fmt"
	"maps"
	"slices"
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
