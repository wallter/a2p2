package delivery

// Holding bytes for messages: what this machine may keep (F1),
// serve (F2), store durably (F10), carry (F9) and what it drops.

import (
	"sort"
)

// winner is the version of message h whose text wins by header: the
// message, or its author's replacement with the highest version, then the
// highest id, text held or not. A withdrawn replacement does not count.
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

// keepable says whether the text of a held record is one this machine may
// keep now, by its own evidence and clock.
func (m *Machine) keepable(h *held, now Time) bool {
	return (h.dropped == Live || h.dropped == Missing) && m.textGone(h.rec, now) == Live
}

// manifestOf is the file list of version v as this machine holds it:
// known says whether the manifest is here.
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

// referenced is F1: whether this machine may keep hash (a manifest or a
// file) for message msg, with the winning version and the reference. While
// the winning version's list has not arrived, what the machine already has
// for the message stays (unserved and unshown: listed says no) until the
// list says whether it is still listed.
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

// earlierLists says whether a version of msg other than v, whose text
// this machine may still keep, lists hash in a manifest held here: the
// bound on keeping bytes while a replacement's manifest is pending (S3).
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
			return true // the earlier list itself, needed to tell what it lists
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

// listed is whether the winning version of msg commits to hash as its
// manifest or lists it in a manifest held here, and its text is one this
// machine may keep: what serving, fetching and carrying require.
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
		return v, FileRef{Hash: hash}, true // a manifest: its size is bounded by MaxManifest
	}
	files, _ := m.manifestOf(v)
	for _, f := range files {
		if f.Hash == hash {
			return v, f, true
		}
	}
	return v, FileRef{}, false
}

// filesOf is what an inbox entry shows for version id: its files, or that
// it has files whose list has not arrived.
func (m *Machine) filesOf(id RecordID) (files []FileRef, pending bool) {
	h := m.get(id)
	if h == nil || h.rec.Manifest == "" {
		return nil, false
	}
	files, known := m.manifestOf(h)
	return append([]FileRef(nil), files...), !known && !m.st.files.invalid[h.rec.Manifest]
}

// dropFiles applies F1 and the staging expiry of F6, then deletes from
// disk what it dropped (F10).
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
			// the version it was for is no longer the one to keep; after an
			// edit no want is left to count its part or finish it
			delete(f.want, k)
			if f.partial[k] != nil {
				delete(f.partial, k)
				f.queue = append(f.queue, partPath(k))
			}
		case m.clock(now) >= j.at+WantLife || j.tries >= WantTries:
			delete(f.want, k)
			f.lapsed[k] = m.clock(now)
			if f.partial[k] != nil { // only the author could finish it, and no want is left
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

// stillReplaceable is S3: the version a staged replacement was asked
// against is still the winning one, readable here, and lists every file
// it keeps, held here for the message.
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

// commitBlob stores verified bytes for msg: on disk first, then the row
// (F10); a crash injected between leaves a file no row names.
func (m *Machine) commitBlob(hash, data string, msg RecordID) bool {
	if !m.writeBlob(hash) {
		return false
	}
	m.rowBlob(hash, data, msg)
	return true
}

// writeBlob puts bytes on disk, synced with their directory: the first
// half of storing them. A crash injected here stops the machine.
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

// rowBlob is the row that makes bytes on disk live for msg.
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

// mayServe is F2 on sender s, for bytes of hash for msg to peer p.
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

// carry is F9 on server s for a permitted request from p that s cannot
// serve: the answer, having started one carry job for what it needs (the
// manifest first, if that is what it lacks). The job is a want for the
// author's next pull, so it is answered only by the author.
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
		return AnsNotYet // the list comes on its own (F12); the file once a request names it again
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
