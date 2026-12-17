// INVARIANT: Attachment retention rules F1 keep, F2 serve, F9 carry, F10 durable (FINDINGS.md); keep earlier-version files while a replacement manifest is unknown.
package delivery

import (
	"sort"
)

func (m *Machine) winner(h *held) *held {
	best := h
	for _, id := range m.st.replaced[h.rec.ID] {
		r := m.get(id)
		if r == nil || r.rec.Author != h.rec.Author || r.dropped == Withdrawn {
			continue
		}
		if m.newer(r.rec, best.rec) {
			best = r
		}
	}
	return best
}

func (m *Machine) keepable(h *held, now Time) bool {
	return (h.dropped == Live || h.dropped == Missing) && m.textGone(h.rec, now) == Live
}

func (m *Machine) manifestOf(v *held) (files []FileRef, known bool) {
	if v.rec.Manifest == "" {
		return nil, true
	}
	x := m.st.files.held[v.rec.Manifest]
	if x == nil {
		return nil, false
	}
	return parseManifest(x.data)
}

func (m *Machine) referenced(msg RecordID, hash string, now Time) (*held, FileRef, bool) {
	v, ref, ok := m.listed(msg, hash, now)
	if ok || v == nil || !m.keepable(v, now) || v.rec.Manifest == "" {
		return v, ref, ok
	}
	if _, known := m.manifestOf(v); known || !m.earlierLists(msg, v, hash, now) {
		return v, ref, false
	}
	f := m.st.files
	k := pkey{msg, hash}
	if x := f.held[hash]; x != nil && (x.serve[msg] || x.local[msg]) {
		return v, FileRef{Hash: hash, Size: len(x.data)}, true
	}
	if p := f.partial[k]; p != nil {
		return v, FileRef{Hash: hash, Size: p.size}, true
	}
	for c := range f.copies {
		if c.msg == msg && c.hash == hash {
			return v, FileRef{Hash: hash}, true
		}
	}
	return v, ref, false
}

func (m *Machine) earlierLists(msg RecordID, v *held, hash string, now Time) bool {
	h := m.get(msg)
	vers := []*held{h}
	for _, id := range m.st.replaced[msg] {
		if r := m.get(id); r != nil && r.rec.Author == h.rec.Author && r.dropped != Withdrawn {
			vers = append(vers, r)
		}
	}
	for _, e := range vers {
		if e == v || !m.keepable(e, now) || e.rec.Manifest == "" {
			continue
		}
		if e.rec.Manifest == hash {
			return true
		}
		files, _ := m.manifestOf(e)
		for _, f := range files {
			if f.Hash == hash {
				return true
			}
		}
	}
	return false
}

func (m *Machine) listed(msg RecordID, hash string, now Time) (*held, FileRef, bool) {
	h := m.get(msg)
	if h == nil || h.rec.Kind != Message || h.dropped == Withdrawn {
		return nil, FileRef{}, false
	}
	v := m.winner(h)
	if !m.keepable(v, now) || v.rec.Manifest == "" {
		return v, FileRef{}, false
	}
	if hash == v.rec.Manifest {
		return v, FileRef{Hash: hash}, true
	}
	files, _ := m.manifestOf(v)
	for _, f := range files {
		if f.Hash == hash {
			return v, f, true
		}
	}
	return v, FileRef{}, false
}

func (m *Machine) filesOf(id RecordID) (files []FileRef, pending bool) {
	h := m.get(id)
	if h == nil || h.rec.Manifest == "" {
		return nil, false
	}
	files, known := m.manifestOf(h)
	return append([]FileRef(nil), files...), !known && !m.st.files.invalid[h.rec.Manifest]
}

func (m *Machine) dropFiles(now Time) {
	f := m.st.files
	if f.empty() {
		return
	}
	for hash, x := range f.held {
		for _, set := range []map[RecordID]bool{x.serve, x.local} {
			for msg := range set {
				if _, _, ok := m.referenced(msg, hash, now); !ok {
					delete(set, msg)
				}
			}
		}
		if len(x.serve) == 0 && len(x.local) == 0 {
			delete(f.held, hash)
			f.queue = append(f.queue, blobPath(hash))
		}
	}
	for k := range f.partial {
		if _, _, ok := m.referenced(k.msg, k.hash, now); !ok {
			delete(f.partial, k)
			f.queue = append(f.queue, partPath(k))
		}
	}
	for k := range f.copies {
		if _, _, ok := m.referenced(k.msg, k.hash, now); !ok {
			delete(f.copies, k)
			f.queue = append(f.queue, copyPath(k))
		}
	}
	for k, j := range f.want {
		v, _, ok := m.listed(k.msg, k.hash, now)
		switch {
		case !ok || v.rec.ID != j.ver:

			delete(f.want, k)
			if f.partial[k] != nil {
				delete(f.partial, k)
				f.queue = append(f.queue, partPath(k))
			}
		case m.clock(now) >= j.at+WantLife || j.tries >= WantTries:
			delete(f.want, k)
			f.lapsed[k] = m.clock(now)
			if f.partial[k] != nil {
				delete(f.partial, k)
				f.queue = append(f.queue, partPath(k))
			}
		}
	}
	for k, at := range f.lapsed {
		if _, _, ok := m.listed(k.msg, k.hash, now); !ok || m.clock(now) >= at+WantLife {
			delete(f.lapsed, k)
		}
	}
	for k := range f.lists {
		if _, _, ok := m.listed(k.msg, k.hash, now); !ok {
			delete(f.lists, k)
		}
	}
	for k := range f.obs {
		if _, _, ok := m.referenced(k.msg, k.hash, now); !ok {
			delete(f.obs, k)
		}
	}
	for n, s := range f.staged {
		if m.clock(now) >= s.at+Day || s.replace != "" && !m.stillReplaceable(s, now) {
			m.dropStaged(n)
		}
	}
	sort.Strings(f.queue)
	f.flush()
}

func (m *Machine) stillReplaceable(s *stagedSend, now Time) bool {
	h := m.get(s.replace)
	if h == nil || h.dropped == Withdrawn {
		return false
	}
	v := m.winner(h)
	if v.rec.ID != s.base || !m.keepable(v, now) {
		return false
	}
	for _, k := range s.kept {
		x := m.st.files.held[k]
		if _, _, ok := m.listed(s.replace, k, now); !ok || x == nil || !x.serve[s.replace] {
			return false
		}
	}
	return true
}

func (m *Machine) dropStaged(n int) {
	f := m.st.files
	s := f.staged[n]
	if s == nil {
		return
	}
	delete(f.staged, n)
	for h := range s.data {
		f.queue = append(f.queue, stagePath(n, h))
	}
}

func (m *Machine) commitBlob(hash, data string, msg RecordID) bool {
	if !m.writeBlob(hash) {
		return false
	}
	m.rowBlob(hash, data, msg)
	return true
}

func (m *Machine) writeBlob(hash string) bool {
	f := m.st.files
	if f.crash {
		return false
	}
	f.unqueue(blobPath(hash))
	f.disk[blobPath(hash)] = true
	if f.fail == "rename" {
		f.fail, f.crash = "", true
		return false
	}
	return true
}

func (m *Machine) rowBlob(hash, data string, msg RecordID) {
	f := m.st.files
	x := f.held[hash]
	if x == nil {
		x = &fileHeld{data: data, serve: map[RecordID]bool{}, local: map[RecordID]bool{}}
		f.held[hash] = x
	}
	x.serve[msg] = true
	delete(x.local, msg)
	k := pkey{msg, hash}
	if f.partial[k] != nil {
		delete(f.partial, k)
		f.queue = append(f.queue, partPath(k))
	}
	delete(f.want, k)
	delete(f.lapsed, k)
}

func (m *Machine) observeFile(k pkey, peer MachineID, a Answer, now Time) {
	o := m.st.files.obs[k]
	if o == nil {
		o = map[MachineID]FileObs{}
		m.st.files.obs[k] = o
	}
	o[peer] = FileObs{Machine: peer, At: now, Answer: a}
}

func (s *Machine) mayServe(p MachineID, msg RecordID, hash string, now Time) (string, bool) {
	if !s.st.view.now[p] {
		return "", false
	}
	x := s.st.files.held[hash]
	if x == nil || !x.serve[msg] {
		return "", false
	}
	v, _, ok := s.listed(msg, hash, now)
	if !ok || !mayRead(s.st.view.adm[p], v.rec) {
		return "", false
	}
	return x.data, true
}

func (s *Machine) carry(p MachineID, msg RecordID, hash string, now Time) Answer {
	f := s.st.files
	if f.mode == FilesOff || !s.st.view.now[p] {
		return AnsNo
	}
	h := s.get(msg)
	if h == nil || h.rec.Kind != Message || h.dropped == Withdrawn || p == h.rec.Author {
		return AnsNo
	}
	v := s.winner(h)
	if !s.keepable(v, now) || v.rec.Manifest == "" || !mayRead(s.st.view.adm[p], v.rec) {
		return AnsNo
	}
	if _, known := s.manifestOf(v); !known {
		if f.invalid[v.rec.Manifest] {
			return AnsNo
		}
		return AnsNotYet
	}
	_, ref, ok := s.listed(msg, hash, now)
	k := pkey{msg, hash}
	if !ok || hash == v.rec.Manifest || ref.Size > MaxFileSize {
		return AnsNo
	}
	if _, ok := f.lapsed[k]; ok {
		return AnsGaveUp
	}
	if _, dup := f.want[k]; dup {
		return AnsNotYet
	}
	if !f.fits(ref.Size) || !f.authorFits(h.rec.Author, ref.Size) {
		return AnsNo
	}
	f.want[k] = wantJob{from: h.rec.Author, ver: v.rec.ID, at: s.clock(now), size: ref.Size}
	return AnsNotYet
}
