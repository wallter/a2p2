package delivery

import (
	"fmt"
)

type opKind uint8

const (
	opSendTo opKind = iota
	opSendAll
	opPull
	opPullLimit1
	opPullLost
	opToggle
	opCrash
	opRead
	opPartialRead
	opPeekCrash
	opHandle
	opAdvance
	opSkew
	opBackup
	opRestore
	opWithdraw
	opReplace
	opDiskLost
	opWithhold
	opAdmit
	opOffer
	opHold
	opRelease
	opRemove
	opVoid
	opLearn
)

var opNames = [...]string{"sendTo", "sendAll", "pull", "pull1", "pullLost", "toggle", "crash",
	"read", "partialRead", "peekCrash", "handle", "advance", "skew", "backup", "restore",
	"withdraw", "replace", "diskLost", "withhold", "admit", "offer", "hold", "release",
	"remove", "void", "learn"}

func pair(k opKind) bool {
	switch k {
	case opSendTo, opPull, opPullLimit1, opPullLost, opOffer, opHold, opRemove, opVoid:
		return true
	}
	return false
}

var skewSteps = []Time{Day, -Day, 3 * Hour, 0}

type op struct {
	k    opKind
	a, b int
}

func (o op) String() string {
	n := "ABCD"
	if o.k >= opWait {
		return fmt.Sprintf("%s(%c,%c)", [...]string{"wait", "answer", "answerLost", "answerCut", "hostile", "honest", "burst", "pullWait"}[o.k-opWait], n[o.a], n[o.b])
	}
	switch o.k {
	case opAdmit:
		return fmt.Sprintf("admit(%c,history=%v)", n[o.a], o.b != 0)
	case opAdvance, opRelease:
		return opNames[o.k]
	}
	if pair(o.k) {
		return fmt.Sprintf("%s(%c,%c)", opNames[o.k], n[o.a], n[o.b])
	}
	return fmt.Sprintf("%s(%c)", opNames[o.k], n[o.a])
}

type agentLog struct {
	keys      map[string]bool
	lastSeq   map[StreamID]int
	lastWrite map[MachineID]int
	confirmed map[MachineID][]RecordID
	shown     []RecordID
}

func newLog() *agentLog {
	return &agentLog{keys: map[string]bool{}, lastSeq: map[StreamID]int{}, lastWrite: map[MachineID]int{},
		confirmed: map[MachineID][]RecordID{}}
}

func (l *agentLog) clone() *agentLog {
	c := newLog()
	for k, v := range l.keys {
		c.keys[k] = v
	}
	for k, v := range l.lastSeq {
		c.lastSeq[k] = v
	}
	for k, v := range l.lastWrite {
		c.lastWrite[k] = v
	}
	c.confirmed = copyHeads(l.confirmed)
	c.shown = append([]RecordID(nil), l.shown...)
	return c
}

type hsnap struct {
	snap   *Snapshot
	logs   map[string]*agentLog
	should map[RecordID]bool
}

type harness struct {
	w       *World
	ids     [4]MachineID
	advance Time
	skewAt  map[MachineID]int

	writeIdx  map[RecordID]int
	recs      map[RecordID]*Record
	restored  map[MachineID]bool
	logs      map[MachineID]map[string]*agentLog
	should    map[MachineID]map[RecordID]bool
	history   map[MachineID]map[RecordID]map[int]bool
	snaps     map[MachineID]*hsnap
	handledBy map[string]bool
	outSlot   int
	err       error

	// hostile: a server that alters its pages; what it sends proves nothing about page use or completeness.
	hostile map[MachineID]bool
}

func newHarness(skews [3]Time, advance Time, outSlot int) *harness {
	h := &harness{w: room("A", "B", "C"), ids: [4]MachineID{"A", "B", "C", ""}, advance: advance, outSlot: outSlot,
		skewAt: map[MachineID]int{}, writeIdx: map[RecordID]int{}, recs: map[RecordID]*Record{}, restored: map[MachineID]bool{},
		logs: map[MachineID]map[string]*agentLog{}, should: map[MachineID]map[RecordID]bool{},
		history: map[MachineID]map[RecordID]map[int]bool{}, snaps: map[MachineID]*hsnap{},
		handledBy: map[string]bool{}}
	for i, id := range h.ids[:3] {
		h.w.SetSkew(id, skews[i])
		h.addMachine(id)
	}
	if outSlot >= 0 {
		h.w.Machine(h.ids[outSlot]).NoInbound = true
	}
	for _, id := range h.ids[:3] {
		h.backup(id)
	}
	h.record()
	return h
}

func (h *harness) exchanged(p, s MachineID, r PullResult) {
	w := h.w

	if len(r.TextTo) > 0 && !w.members[p] && w.knows(s, p) {
		h.fail("Q13: %s sent text to %s, which it knows was removed", s, p)
	}
	if len(r.TextFrom) > 0 && !w.members[s] && w.knows(p, s) {
		h.fail("Q13: %s offered text to %s, which it knows was removed", p, s)
	}

	for _, id := range r.TextTo {
		if h.recs[id] != nil && w.knows(s, p) && !mayRead(w.admission[p], h.recs[id]) {
			h.fail("Q14: %s gave %s text from before its admission", s, p)
		}
	}
	for _, id := range r.TextFrom {
		if h.recs[id] != nil && w.knows(p, s) && !mayRead(w.admission[s], h.recs[id]) {
			h.fail("Q14: %s offered %s text from before its admission", p, s)
		}
	}
}

func (h *harness) completePull(a, b MachineID) {
	if len(h.w.Machine(b).withhold) != 0 || h.hostile[b] || h.hostile[a] {
		return
	}
	for id := range h.should[b] {
		if au := h.recs[id].Author; h.w.Machine(a).st.view.ever[au] && (au == b || h.w.Machine(b).st.view.ever[au]) {
			h.should[a][id] = true
		}
	}
}

func (h *harness) addMachine(id MachineID) {
	h.logs[id] = map[string]*agentLog{}
	for _, a := range h.w.Machine(id).agents {
		h.logs[id][a] = newLog()
	}
	h.should[id] = map[RecordID]bool{}
}

func (h *harness) fail(format string, args ...any) {
	if h.err == nil {
		h.err = fmt.Errorf(format, args...)
	}
}

func (h *harness) wrote(m MachineID, id RecordID) {
	if _, ok := h.writeIdx[id]; !ok {
		h.writeIdx[id] = len(h.writeIdx) + 1
		h.recs[id] = h.w.Machine(m).get(id).rec
	}
	h.should[m][id] = true
}

func (h *harness) follows(r *Record, x RecordID) bool {
	seen := map[RecordID]bool{}
	todo := []*Record{r}
	for len(todo) > 0 {
		c := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		for _, p := range c.preds() {
			if p.ID == x {
				return true
			}
			if !seen[p.ID] && h.recs[p.ID] != nil {
				seen[p.ID] = true
				todo = append(todo, h.recs[p.ID])
			}
		}
	}
	return false
}

func (h *harness) wantLate(l *agentLog, r *Record) bool {
	for _, x := range l.confirmed[r.Author] {
		if !h.follows(r, x) {
			return true
		}
	}
	return false
}

func (h *harness) backup(id MachineID) {
	s := &hsnap{snap: h.w.Backup(id), logs: map[string]*agentLog{}, should: map[RecordID]bool{}}
	for a, l := range h.logs[id] {
		s.logs[a] = l.clone()
	}
	for r := range h.should[id] {
		s.should[r] = true
	}
	h.snaps[id] = s
}

func (h *harness) newestOwnMessage(m *Machine) RecordID {
	var best *Record
	for _, x := range m.st.recs {
		if x.rec.Author == m.ID && x.rec.Kind == Message && x.dropped == Live &&
			(best == nil || h.writeIdx[x.rec.ID] > h.writeIdx[best.ID]) {
			best = x.rec
		}
	}
	if best == nil {
		return ""
	}
	return best.ID
}
