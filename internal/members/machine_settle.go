package members

import (
	"container/heap"
	"sort"
)

func (m *Machine) settle() bool {
	if len(m.open) == 0 || !m.dirty {
		return false
	}
	m.dirty = false
	st := m.candidateState()
	var still [][2]string
	released := false
	for _, pair := range m.open {
		a := m.refusedOrSet(pair[0])
		if !notAdminFork(st, pair) && !removedSince(st, a.Author, pair) {
			still = append(still, pair)
			continue
		}
		k := position(a)
		m.settled[k] = true
		if e, ok := m.refused[pair[1]]; ok {
			delete(m.refused, pair[1])
			heap.Push(&m.queue, queued{m.arrival[e.ID], e})
			released = true
		}
	}
	m.open = still
	return released
}

func (m *Machine) refusedOrSet(id string) entry {
	e, _ := m.known(id)
	return e
}

func (m *Machine) candidateState() State {
	all := map[string]entry{}
	for _, src := range []map[string]entry{m.set, m.refused, m.held} {
		for id, e := range src {
			all[id] = e
		}
	}
	for changed := true; changed; {
		changed = false
		for id, e := range all {
			for _, p := range e.Parents {
				if _, ok := all[p]; !ok {
					delete(all, id)
					changed = true
					break
				}
			}
		}
	}
	cand := make([]entry, 0, len(all))
	for _, e := range all {
		cand = append(cand, e)
	}
	return m.rules.resolveRoom(m.root.ID, cand)
}

func notAdminFork(st State, pair [2]string) bool {
	return st.Effects[pair[0]].Reason == ReasonNotAdmin && st.Effects[pair[1]].Reason == ReasonNotAdmin
}

func removedSince(st State, k string, pair [2]string) bool {
	for _, set := range st.unseen[k] {
		if set[pair[0]] && set[pair[1]] {
			return true
		}
	}
	return false
}

func (m *Machine) Evidence() [][2]string { return append([][2]string(nil), m.evidence...) }

func (m *Machine) entries() []entry {
	depth := map[string]int{}
	var d func(id string) int
	d = func(id string) int {
		if v, ok := depth[id]; ok {
			return v
		}
		v := 0
		for _, p := range m.set[id].Parents {
			if x := d(p) + 1; x > v {
				v = x
			}
		}
		depth[id] = v
		return v
	}
	out := make([]entry, 0, len(m.set))
	for _, id := range sortedKeys(m.set) {
		d(id)
		out = append(out, m.set[id])
	}
	sort.SliceStable(out, func(i, j int) bool { return depth[out[i].ID] < depth[out[j].ID] })
	return out
}

func (m *Machine) offer() []entry {
	out := m.entries()
	var rest []entry
	for _, src := range []map[string]entry{m.held, m.refused} {
		for _, e := range src {
			rest = append(rest, e)
		}
	}
	sort.Slice(rest, func(i, j int) bool { return m.arrival[rest[i].ID] < m.arrival[rest[j].ID] })
	return append(out, rest...)
}

func (m *Machine) State() State { return m.rules.resolveRoom(m.root.ID, m.entries()) }

func contains(ids []string, id string) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}
