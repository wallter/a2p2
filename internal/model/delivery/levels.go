package delivery

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

type Level uint8

const (
	All Level = iota
	Addressed
	None
)

func (l Level) String() string { return [...]string{"all", "addressed", "none"}[l] }

func MarkedForEveryone(text string) bool {
	const tag = "@everyone"
	if len(text) < len(tag) || !strings.EqualFold(text[:len(tag)], tag) {
		return false
	}
	if len(text) == len(tag) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(text[len(tag):])
	return unicode.IsSpace(r) || unicode.IsPunct(r)
}

func (h *held) marked() (marked, known bool) {
	switch h.dropped {
	case Live:
		return MarkedForEveryone(h.body), true
	case Missing:
		return false, false
	}
	return false, true
}

func (l Level) admits(h *held) bool {
	switch l {
	case All:
		return true
	case Addressed:
		if len(h.rec.To) > 0 {
			return true
		}
		marked, known := h.marked()
		return marked || !known
	}
	return false
}

func (g *agentState) listed(r *Record) bool {
	_, a := g.receipts[string(r.ID)]
	_, b := g.receipts["x:"+string(r.ID)]
	return a || b
}

func (g *agentState) keptOut(h *held) bool {
	return !g.listed(h.rec) && (!g.level.admits(h) || g.skip[h.rec.ID])
}

func (m *Machine) unconfirmed(g *agentState, agent string, r *Record) bool {
	return g.inTime(r, m.ID, agent) && !g.seen[string(r.ID)] && !g.seen["x:"+string(r.ID)] &&
		!m.handledByAgent(r.ID, agent)
}

func (w *World) SetLevel(id MachineID, agent string, l Level) error {
	m, err := w.awake(id)
	if err != nil {
		return err
	}
	g := m.st.agents[agent]
	if g == nil {
		return ErrNoMachine
	}
	for _, h := range m.st.recs {
		r := h.rec
		if !relevant(r, m.ID, agent) || !m.unconfirmed(g, agent, r) {
			continue
		}
		if !g.listed(r) && !g.level.admits(h) && l.admits(h) {
			g.skip[r.ID] = true
		}
	}
	g.level = l
	return nil
}

func (w *World) Skipped(id MachineID, agent string) []Entry {
	m := w.machines[id]
	m.prune(w.Now)
	g := m.st.agents[agent]
	if g == nil {
		return nil
	}
	var out []Entry
	for _, h := range m.st.recs {
		r := h.rec
		if !relevant(r, m.ID, agent) || !g.keptOut(h) || !m.unconfirmed(g, agent, r) {
			continue
		}
		if e := m.threadEntry(h); e != nil {
			out = append(out, *e)
		}
	}
	sortEntries(out)
	return out
}
