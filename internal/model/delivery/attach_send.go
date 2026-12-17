package delivery

import (
	"fmt"
	"sort"
	"strings"
)

func (w *World) PutLocalFile(id MachineID, path, data string) {
	if w.localFiles == nil {
		w.localFiles = map[MachineID]map[string]string{}
	}
	if w.localFiles[id] == nil {
		w.localFiles[id] = map[string]string{}
	}
	w.localFiles[id][path] = data
}

type proposal struct {
	machine MachineID
	agent   string
	msg     Msg
	replace RecordID
	files   []FileRef
	state   int
}

func (w *World) SendFiles(id MachineID, agent string, msg Msg, paths ...string) (int, error) {
	return w.propose(id, agent, msg, "", paths)
}

func (w *World) ReplaceWithFiles(id MachineID, agent string, ref RecordID, text string, paths ...string) (int, error) {
	return w.propose(id, agent, Msg{Body: text}, ref, paths)
}

func (w *World) propose(id MachineID, agent string, msg Msg, ref RecordID, paths []string) (int, error) {
	m, err := w.awake(id)
	if err != nil {
		return 0, err
	}
	if msg.Body == "" || len(paths) == 0 || len(paths) > MaxFiles {
		return 0, ErrNotAllow
	}
	p := &proposal{machine: id, agent: agent, msg: msg, replace: ref}
	st := &stagedSend{at: m.clock(w.Now), data: map[string]string{}, replace: ref}
	if ref != "" {
		t := m.get(ref)
		if t == nil || t.rec.Author != id {
			return 0, ErrNotHeld
		}
		st.base = m.winner(t).rec.ID
	}
	total := 0
	for _, path := range paths {
		var data, name string
		if h, ok := strings.CutPrefix(path, "sha384:"); ok {
			t := m.get(ref)
			if ref == "" || t == nil {
				return 0, ErrNotHeld
			}
			_, fr, ok := m.listed(ref, h, w.Now)
			x := m.st.files.held[h]
			if !ok || x == nil || !x.serve[ref] || h == m.winner(t).rec.Manifest {
				return 0, ErrNotHeld
			}
			data, name = x.data, fr.Name
			st.kept = append(st.kept, h)
		} else {
			d, ok := w.localFiles[id][path]
			if !ok || d == "" {
				return 0, ErrNotHeld
			}
			data, name = d, path
		}
		if len(data) > MaxFileSize {
			return 0, ErrTooLarge
		}
		h := hashBody(data)
		if _, dup := st.data[h]; dup {
			return 0, ErrNotAllow
		}
		p.files = append(p.files, FileRef{Name: name, Size: len(data), Hash: h})
		st.data[h] = data
		total += len(data)
	}
	if !m.st.files.fits(total) {
		return 0, ErrNoSpace
	}
	n := len(w.proposals)
	w.proposals = append(w.proposals, p)
	m.st.files.staged[n] = st
	for h := range st.data {
		m.st.files.disk[stagePath(n, h)] = true
	}
	return n, nil
}

func (w *World) Decide(id MachineID, n int, approve bool) (RecordID, error) {
	if n < 0 || n >= len(w.proposals) || w.proposals[n].machine != id || w.proposals[n].state != 0 {
		return "", ErrNoProposal
	}
	p := w.proposals[n]
	m, err := w.awake(id)
	if err != nil {
		return "", err
	}
	f := m.st.files
	st := f.staged[n]
	if st == nil {
		p.state = 2
		return "", ErrNoProposal
	}
	fail := func(state int, e error) (RecordID, error) {
		p.state = state
		m.dropStaged(n)
		f.flush()
		return "", e
	}
	if !approve {
		return fail(2, nil)
	}
	for _, fr := range p.files {
		if hashBody(st.data[fr.Hash]) != fr.Hash {
			return fail(3, ErrBadFile)
		}
	}
	if p.replace != "" && !m.stillReplaceable(st, w.Now) {
		return fail(3, ErrNotHeld)
	}
	w.nextSalt++
	man := encodeManifest(fmt.Sprintf("salt-%d", w.nextSalt), p.files)

	for _, h := range append([]string{hashBody(man)}, keysOf(st.data)...) {
		if !m.writeBlob(h) {
			return "", ErrStopped
		}
	}
	var rid, msg RecordID
	f.hold = true
	defer func() { f.hold = false; f.flush() }()
	if p.replace != "" {
		rid, err = w.amend(id, p.agent, p.replace, Replace, p.msg.Body, hashBody(man))
		msg = p.replace
	} else {
		rid, err = w.send(id, p.agent, p.msg, hashBody(man))
		msg = rid
	}
	if err != nil {
		return fail(3, err)
	}
	w.anyFiles = true
	p.state = 1
	m.rowBlob(hashBody(man), man, msg)
	for _, fr := range p.files {
		m.rowBlob(fr.Hash, st.data[fr.Hash], msg)
	}
	m.dropStaged(n)
	m.dropFiles(w.Now)
	return rid, nil
}

func keysOf(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (w *World) Waiting(n int) bool {
	return n >= 0 && n < len(w.proposals) && w.proposals[n].state == 0 &&
		w.machines[w.proposals[n].machine].st.files.staged[n] != nil
}

func (w *World) Staged(id MachineID) bool {
	f := w.machines[id].st.files
	if len(f.staged) > 0 {
		return true
	}
	for p := range f.disk {
		if strings.HasPrefix(p, "stage/") {
			return true
		}
	}
	return false
}
