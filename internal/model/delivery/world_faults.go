package delivery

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
		m.epoch, m.seq, m.last, m.parted = 0, 0, nil, false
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
	m.epoch, m.seq, m.last, m.parted = 0, 0, nil, false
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
