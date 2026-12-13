package delivery

// Sending files: staging the bytes when an agent asks, the proposal
// a person decides, and Decide writing the message with its manifest (F6, F8).

import (
	"fmt"
	"sort"
	"strings"
)

// PutLocalFile puts a file on machine id's disk, outside a2p2.
func (w *World) PutLocalFile(id MachineID, path, data string) {
	if w.localFiles == nil {
		w.localFiles = map[MachineID]map[string]string{}
	}
	if w.localFiles[id] == nil {
		w.localFiles[id] = map[string]string{}
	}
	w.localFiles[id][path] = data
}

// proposal is a send with files waiting for a person (F6).
type proposal struct {
	machine MachineID
	agent   string
	msg     Msg
	replace RecordID
	files   []FileRef
	state   int // 0 waiting, 1 approved, 2 declined, 3 failed
}

// SendFiles asks to send msg with the local files at paths. The files are
// copied into staging now; nothing is written until a person decides.
func (w *World) SendFiles(id MachineID, agent string, msg Msg, paths ...string) (int, error) {
	return w.propose(id, agent, msg, "", paths)
}

// ReplaceWithFiles asks to replace one of this machine's messages with new
// text and files. A path "sha384:<hash>" names a file the version being
// replaced lists, kept by listing it again (F8).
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
			d, ok := w.localFiles[id][path] // opened once; these bytes are what is staged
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

// Decide is the person's decision on machine id about request n.
// Approved, the staged bytes are checked against their digests again and
// the message is written with its manifest; the machine holds the
// manifest and the files for it. Declined, expired, voided or failed:
// nothing is written and staging is deleted.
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
	if st == nil { // expired, or the machine's admission was voided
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
		return fail(3, ErrNotHeld) // S3: the version it replaces changed, or a kept file went
	}
	w.nextSalt++
	man := encodeManifest(fmt.Sprintf("salt-%d", w.nextSalt), p.files)
	// F10: the bytes are on disk before the record that makes them live; a
	// crash here publishes nothing, and the restart removes the files.
	for _, h := range append([]string{hashBody(man)}, keysOf(st.data)...) {
		if !m.writeBlob(h) {
			return "", ErrStopped
		}
	}
	var rid, msg RecordID
	f.hold = true // the record and its rows are one transaction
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
	m.rowBlob(hashBody(man), man, msg) // with the record, in one transaction
	for _, fr := range p.files {
		m.rowBlob(fr.Hash, st.data[fr.Hash], msg)
	}
	m.dropStaged(n)
	m.dropFiles(w.Now) // flushes; a replacement may have dropped an earlier file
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

// Waiting reports whether request n still waits for a person.
func (w *World) Waiting(n int) bool {
	return n >= 0 && n < len(w.proposals) && w.proposals[n].state == 0 &&
		w.machines[w.proposals[n].machine].st.files.staged[n] != nil
}

// Staged reports whether machine id holds staged bytes, in rows or on disk.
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
