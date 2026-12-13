package delivery

// Fetching and carrying bytes: the transfer record, verified receive
// (F3), Fetch and upload (F4, F9), the exchange after a pull, and AskList.

import (
	"errors"
	"sort"
)

// Transfer is one movement of bytes, recorded with what the sender's view
// and the true grants said at that moment.
type Transfer struct {
	From, To  MachineID
	Msg       RecordID
	Hash      string
	Bytes     int
	Upload    bool
	ByAuthor  bool // the sender wrote the message
	Permitted bool // the sender saw To as a member, and the true grants let To read the version
	Keeps     bool // the receiver may keep it (F1)
}

func (w *World) noteTransfer(from, to *Machine, k pkey, n int, upload bool) {
	v, _, _ := from.listed(k.msg, k.hash, w.Now)
	_, _, keeps := to.referenced(k.msg, k.hash, w.Now)
	w.transfers = append(w.transfers, Transfer{From: from.ID, To: to.ID, Msg: k.msg, Hash: k.hash, Bytes: n,
		Upload: upload, Keeps: keeps, ByAuthor: v != nil && v.rec.Author == from.ID,
		Permitted: from.st.view.now[to.ID] && v != nil && mayRead(w.admission[to.ID], v.rec) && !w.voided(to.ID)})
}

// Transfers returns every movement of bytes so far.
func (w *World) Transfers() []Transfer { return append([]Transfer(nil), w.transfers...) }

// receive is F3 for bytes coming to m for k from sender, declared total
// total: checked before any byte is taken, verified as a whole.
func (w *World) receive(m, from *Machine, k pkey, ref FileRef, data string, max int, upload bool) (FetchResult, error) {
	f := m.st.files
	isManifest := m.isManifestKey(k)
	switch {
	case isManifest && len(data) > MaxManifest, !isManifest && len(data) != ref.Size:
		m.observeFile(k, from.ID, AnsNo, w.Now)
		return FetchResult{}, ErrBadFile // the declared total is wrong: refused before receiving
	case isManifest && f.partial[k] == nil && !f.fits(len(data)):
		return FetchResult{}, ErrNoSpace // a manifest's total is known from the response, before its bytes
	case f.crash:
		return FetchResult{}, ErrNotAllow // crashed: nothing until the restart
	}
	have := ""
	if p := f.partial[k]; p != nil {
		have = p.data
	}
	part := ""
	if len(have) < len(data) {
		part = data[len(have):]
	}
	if max > 0 && len(part) > max {
		part = part[:max]
	}
	w.noteTransfer(from, m, k, len(part), upload)
	m.observeFile(k, from.ID, AnsHas, w.Now)
	got := have + part
	if len(got) < len(data) {
		if f.partial[k] == nil {
			f.unqueue(partPath(k))
			f.disk[partPath(k)] = true
		}
		f.partial[k] = &partHeld{data: got, size: len(data)}
		return FetchResult{Got: len(part)}, nil
	}
	if hashBody(got) != k.hash {
		if f.partial[k] != nil {
			delete(f.partial, k)
			f.queue = append(f.queue, partPath(k))
			f.flush()
		}
		return FetchResult{Got: len(part)}, ErrBadFile
	}
	if _, valid := parseManifest(got); isManifest && !valid {
		f.invalid[k.hash] = true // its hash is signed: no other holder can have other bytes (F12)
		delete(f.want, k)
		if f.partial[k] != nil {
			delete(f.partial, k)
			f.queue = append(f.queue, partPath(k))
			f.flush()
		}
		return FetchResult{Got: len(part)}, ErrBadFile
	}
	if !m.commitBlob(k.hash, got, k.msg) {
		return FetchResult{Got: len(part)}, nil // crashed before the row: lost, as on a real crash
	}
	if isManifest {
		m.dropFiles(w.Now) // the list may no longer list what was kept while it was pending
	}
	f.flush()
	return FetchResult{Got: len(part), Complete: true}, nil
}

// FetchOpt shapes one fetch request.
type FetchOpt struct {
	Max int // at most this many bytes in this response (0: the rest)
}

// FetchResult says what one fetch did.
type FetchResult struct {
	Got      int  // bytes received in this request
	Complete bool // the whole file is here and verified
	Local    bool // already held here for another message: nothing transferred
}

// shownVersion says whether agent g was shown version v's text.
func shownVersion(g *agentState, msg RecordID, v *held) bool {
	return g.shownVer[v.rec.ID] || g.seenMsg[msg] == v.rec.ID
}

// Fetch is agent on machine id asking server for file hash of message
// msg. The agent must have been shown the version that lists the file
// (F4); a complete file is copied for the agent after permission is
// checked again (F3).
func (w *World) Fetch(id MachineID, agent string, msg RecordID, hash string, server MachineID, opt FetchOpt) (FetchResult, error) {
	m, err := w.awake(id)
	if err != nil {
		return FetchResult{}, err
	}
	g := m.st.agents[agent]
	v, _, ok := m.listed(msg, hash, w.Now)
	if g == nil || v == nil || !shownVersion(g, msg, v) {
		return FetchResult{}, ErrNotAllow
	}
	if !ok || hash == v.rec.Manifest {
		return FetchResult{}, ErrFileGone
	}
	r, err := w.fetch(m, msg, hash, server, opt)
	if err != nil || !r.Complete {
		return r, err
	}
	v, _, ok = m.listed(msg, hash, w.Now)
	x := m.st.files.held[hash]
	if !ok || x == nil || !shownVersion(g, msg, v) {
		return r, ErrFileGone
	}
	k := ckey{agent, msg, hash}
	f := m.st.files
	if _, done := f.copies[k]; !done {
		if !f.fits(len(x.data)) {
			return r, ErrNoSpace
		}
		f.disk[tmpPath(copyPath(k))] = true // written under a temporary name, then renamed
		if f.fail == "copy" {
			f.fail, f.crash = "", true
			return r, ErrStopped
		}
		delete(f.disk, tmpPath(copyPath(k)))
		f.unqueue(copyPath(k))
		f.disk[copyPath(k)] = true
		f.copies[k] = x.data
	}
	return r, nil
}

func (w *World) fetch(m *Machine, msg RecordID, hash string, server MachineID, opt FetchOpt) (FetchResult, error) {
	_, ref, ok := m.listed(msg, hash, w.Now)
	if !ok {
		return FetchResult{}, ErrFileGone
	}
	f := m.st.files
	k := pkey{msg, hash}
	isManifest := m.isManifestKey(k)
	if !isManifest && (ref.Size > MaxFileSize || ref.Size < 1) {
		return FetchResult{}, ErrTooLarge // refused before anything is scheduled
	}
	if x := f.held[hash]; x != nil {
		if !x.serve[msg] {
			x.local[msg] = true
		}
		return FetchResult{Complete: true, Local: true}, nil
	}
	if !isManifest && f.partial[k] == nil && !f.fits(ref.Size) {
		return FetchResult{}, ErrNoSpace
	}
	s, err := w.awake(server)
	if err != nil {
		return FetchResult{}, err
	}
	if server == m.ID || !m.st.view.now[server] {
		return FetchResult{}, ErrNotAllow
	}
	if s.NoInbound {
		v, _, _ := m.listed(msg, hash, w.Now)
		if _, dup := f.want[k]; !dup && !m.NoInbound && v.rec.Author == server && (isManifest || f.fits(ref.Size)) {
			// the author uploads when it next pulls from here (F9)
			f.want[k] = wantJob{from: server, ver: v.rec.ID, at: m.clock(w.Now), size: ref.Size}
		}
		return FetchResult{}, ErrNoDial
	}
	data, ok := s.mayServe(m.ID, msg, hash, w.Now)
	if !ok {
		a := s.carry(m.ID, msg, hash, w.Now)
		m.observeFile(k, server, a, w.Now)
		if a == AnsNotYet {
			return FetchResult{}, ErrNotYet
		}
		return FetchResult{}, ErrNotHeldFile // "gave up" and "not held" both end this request
	}
	if w.tamperFile != nil {
		data = w.tamperFile(server, hash, data)
	}
	return w.receive(m, s, k, ref, data, opt.Max, false)
}

// upload sends from from to to what to wants for k, over
// from's own connection: F2 on the sender, F3 and "asked for" on the
// receiver.
func (w *World) upload(from, to *Machine, k pkey) {
	j, asked := to.st.files.want[k]
	v, _, listed := to.listed(k.msg, k.hash, w.Now)
	if !asked || j.from != from.ID || !listed || v.rec.ID != j.ver || v.rec.Author != from.ID ||
		to.clock(w.Now) >= j.at+WantLife || !to.st.view.now[from.ID] {
		return // authorised before any byte is read
	}
	data, ok := from.mayServe(to.ID, k.msg, k.hash, w.Now)
	if !ok {
		return
	}
	_, ref, ok := to.listed(k.msg, k.hash, w.Now)
	isManifest := to.isManifestKey(k)
	if !ok || !isManifest && (ref.Size > MaxFileSize || ref.Size < 1 || to.st.files.partial[k] == nil && !to.st.files.fits(ref.Size)) {
		return
	}
	if w.tamperFile != nil {
		data = w.tamperFile(from.ID, k.hash, data)
	}
	w.receive(to, from, k, ref, data, 0, true)
}

// wants is what machine m asks for: what it wants, the manifests of the
// versions it may read, and, when it keeps, every file it may keep.
func (m *Machine) wants(now Time) []pkey {
	set := map[pkey]bool{}
	for k := range m.st.files.want {
		set[k] = true
	}
	f := m.st.files
	for id, h := range m.st.recs {
		if h.rec.Kind != Message || h.dropped == Withdrawn {
			continue
		}
		v := m.winner(h)
		if v.rec.Manifest == "" || !m.keepable(v, now) {
			continue
		}
		files, known := m.manifestOf(v)
		if !known {
			if k := (pkey{id, v.rec.Manifest}); !f.invalid[k.hash] && f.lists[k].fails < ListTries {
				set[k] = true
			}
			continue
		}
		if m.st.files.mode == Keep {
			for _, f := range files {
				if x := m.st.files.held[f.Hash]; x == nil && f.Size <= MaxFileSize && f.Size > 0 {
					set[pkey{id, f.Hash}] = true
				}
			}
		}
	}
	var out []pkey
	for k := range set {
		out = append(out, k)
	}
	// manifests before files, then by message and hash
	sort.Slice(out, func(i, j int) bool {
		mi, mj := m.isManifestKey(out[i]), m.isManifestKey(out[j])
		if mi != mj {
			return mi
		}
		if out[i].msg != out[j].msg {
			return out[i].msg < out[j].msg
		}
		return out[i].hash < out[j].hash
	})
	return out
}

func (m *Machine) isManifestKey(k pkey) bool {
	h := m.get(k.msg)
	return h != nil && m.winner(h).rec.Manifest == k.hash
}

// exchangeFiles runs after every pull from p to s that delivered its
// answer: p fetches over its connection what it wants and s holds; and
// when s cannot dial p, s's answer carries a want (at most MaxWants,
// deduplicated) for files of messages p wrote, which p uploads (F9).
// Manifests go first, so a file can be checked against its list.
func (w *World) exchangeFiles(p, s *Machine) {
	if !w.anyFiles {
		return
	}
	for pass := 0; pass < 2; pass++ { // the second pass asks for files of lists the first one got
		for _, k := range p.wants(w.Now) {
			_, err := w.fetch(p, k.msg, k.hash, s.ID, FetchOpt{})
			if x := p.st.files.held[k.hash]; x != nil && x.serve[k.msg] {
				delete(p.st.files.want, k)
				delete(p.st.files.lists, k)
			} else if err != nil && pass == 0 && p.isManifestKey(k) && !errors.Is(err, ErrNoDial) {
				t := p.st.files.lists[k]
				t.fails++
				p.st.files.lists[k] = t
			}
		}
		if !p.NoInbound {
			continue // s can dial p: it fetches when it pulls
		}
		n := 0
		for _, k := range s.wants(w.Now) {
			h := s.get(k.msg)
			if h == nil || h.rec.Author != p.ID || n == MaxWants {
				continue // a want goes only to the message's author
			}
			n++
			manifest := s.isManifestKey(k)
			if _, issued := s.st.files.want[k]; !issued {
				j := wantJob{from: p.ID, ver: s.winner(h).rec.ID, at: s.clock(w.Now)}
				if !manifest {
					_, ref, _ := s.listed(k.msg, k.hash, w.Now)
					if !s.st.files.fits(ref.Size) || !s.st.files.authorFits(p.ID, ref.Size) {
						continue
					}
					j.size = ref.Size // Keep: a want issued now, reserved
				}
				s.st.files.want[k] = j
			}
			w.upload(p, s, k)
			switch x := s.st.files.held[k.hash]; {
			case x != nil && x.serve[k.msg]:
				delete(s.st.files.want, k)
				delete(s.st.files.lists, k)
			case manifest:
				delete(s.st.files.want, k) // a manifest's want lives for one answer; F12 counts the tries
				if pass == 0 {
					t := s.st.files.lists[k]
					t.fails++
					s.st.files.lists[k] = t
				}
			case pass == 0:
				if j, ok := s.st.files.want[k]; ok {
					j.tries++
					s.st.files.want[k] = j
				}
			}
		}
	}
	p.dropFiles(w.Now)
	s.dropFiles(w.Now)
	p.st.files.flush()
	s.st.files.flush()
}

// AskList is an agent or a person on machine id asking again for the
// file list of message msg after it was reported unavailable (F12).
func (w *World) AskList(id MachineID, msg RecordID) {
	m := w.machines[id]
	if h := m.get(msg); h != nil {
		delete(m.st.files.lists, pkey{msg, m.winner(h).rec.Manifest})
	}
}
