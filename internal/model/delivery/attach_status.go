package delivery

import (
	"sort"
	"strings"
)

func (w *World) SetFileBudget(id MachineID, bytes int) { w.machines[id].st.files.budget = bytes }

func (w *World) SetFileMode(id MachineID, mode FileMode) { w.machines[id].st.files.mode = mode }

func (w *World) FailFiles(id MachineID, point string) { w.machines[id].st.files.fail = point }

type FileState uint8

const (
	FileGone FileState = iota + 1
	FileListPending
	FileHere
	FilePartial
	FileComing
	FileNotAsked
	FileFetchable
	FileUnavailable
	FileListInvalid
	FileListUnavailable
)

func (s FileState) String() string {
	return [...]string{"?", "gone", "list-pending", "here", "partial", "coming", "not-asked", "fetchable", "unavailable", "list-invalid", "list-unavailable"}[s]
}

type FileInfo struct {
	State   FileState
	Why     Reason
	Holders []FileObs
}

func (w *World) FileStatus(id MachineID, msg RecordID, hash string) FileInfo {
	m := w.machines[id]
	m.prune(w.Now)
	var info FileInfo
	k := pkey{msg, hash}
	var peers []MachineID
	for p := range m.st.files.obs[k] {
		peers = append(peers, p)
	}
	sort.Slice(peers, func(i, j int) bool { return peers[i] < peers[j] })
	for _, p := range peers {
		info.Holders = append(info.Holders, m.st.files.obs[k][p])
	}
	v, _, ok := m.referenced(msg, hash, w.Now)
	switch {
	case !ok:
		info.State = FileGone
		h := m.get(msg)
		switch {
		case h == nil:
			info.Why = Missing
		case h.dropped == Withdrawn:
			info.Why = Withdrawn
		case !m.keepable(v, w.Now):
			info.Why = m.textGone(v.rec, w.Now)
			if info.Why == Live {
				info.Why = v.dropped
			}
		default:
			if _, known := m.manifestOf(v); !known {
				mk := pkey{msg, v.rec.Manifest}
				switch {
				case m.st.files.invalid[mk.hash]:
					info.State = FileListInvalid
				case m.st.files.lists[mk].fails >= ListTries:
					info.State = FileListUnavailable
				default:
					info.State = FileListPending
				}
			} else {
				info.Why = Live
			}
		}
	case m.st.files.held[hash] != nil:
		info.State = FileHere
	case m.st.files.partial[k] != nil:
		info.State = FilePartial
	case m.st.files.wanting(k):
		info.State = FileComing
	case m.st.files.hasLapsed(k):
		info.State = FileUnavailable
	default:
		info.State = FileNotAsked
		for _, o := range info.Holders {
			if !m.st.view.now[o.Machine] {
				continue
			}
			switch {
			case o.Answer == AnsNotYet:
				info.State = FileComing
			case o.Answer == AnsHas && info.State != FileComing:
				info.State = FileFetchable
			case info.State == FileNotAsked:
				info.State = FileUnavailable
			}
		}
	}
	return info
}

func (w *World) FileBytes(id MachineID, hash string) (string, bool) {
	x := w.machines[id].st.files.held[hash]
	if x == nil {
		return "", false
	}
	return x.data, true
}

func (w *World) HoldsAnyOf(id MachineID, hash string) bool {
	f := w.machines[id].st.files
	if f.held[hash] != nil {
		return true
	}
	for k := range f.partial {
		if k.hash == hash {
			return true
		}
	}
	for k := range f.copies {
		if k.hash == hash {
			return true
		}
	}
	for _, s := range f.staged {
		if _, ok := s.data[hash]; ok {
			return true
		}
	}
	for p := range f.disk {
		if strings.HasSuffix(p, "/"+hash) {
			return true
		}
	}
	return false
}

func (w *World) CopyFor(id MachineID, agent string, msg RecordID, hash string) bool {
	_, ok := w.machines[id].st.files.copies[ckey{agent, msg, hash}]
	return ok
}

func (w *World) ManifestOf(id MachineID, msg RecordID) ([]FileRef, bool) {
	m := w.machines[id]
	h := m.get(msg)
	if h == nil {
		return nil, false
	}
	return m.manifestOf(m.winner(h))
}

func (w *World) TamperFiles(fn func(server MachineID, hash, data string) string) { w.tamperFile = fn }
