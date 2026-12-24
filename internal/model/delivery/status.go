package delivery

import (
	"sort"
)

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
