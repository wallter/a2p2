package delivery

// What a reader is told about a file (F5): FileStatus and its
// answers, and the settings and test hooks around them.

import (
	"sort"
	"strings"
)

// SetFileBudget sets machine id's budget for file bytes (0: none).
func (w *World) SetFileBudget(id MachineID, bytes int) { w.machines[id].st.files.budget = bytes }

// SetFileMode sets machine id's file mode: Carry (default), FilesOff or Keep.
func (w *World) SetFileMode(id MachineID, mode FileMode) { w.machines[id].st.files.mode = mode }

// FailFiles makes machine id crash at its next point (test hook): "rename"
// after a file is written and before its row, "commit" after rows are
// removed and before the files are deleted.
func (w *World) FailFiles(id MachineID, point string) { w.machines[id].st.files.fail = point }

// FileState is what a reader is told about one file of one message (F5).
type FileState uint8

const (
	FileGone            FileState = iota + 1 // no version this machine may keep lists it: see Why
	FileListPending                          // the version has files, and their list has not arrived
	FileHere                                 // verified bytes are here
	FilePartial                              // part of it is here
	FileComing                               // a member said "not yet", or this machine asked a peer it cannot dial
	FileNotAsked                             // nobody has been asked yet
	FileFetchable                            // a current member answered that it held it
	FileUnavailable                          // every member asked said not held or gave up, or this machine's want lapsed
	FileListInvalid                          // the list matched its hash and is not valid: nothing is fetched
	FileListUnavailable                      // the list did not arrive after ListTries answers; AskList tries again
)

func (s FileState) String() string {
	return [...]string{"?", "gone", "list-pending", "here", "partial", "coming", "not-asked", "fetchable", "unavailable", "list-invalid", "list-unavailable"}[s]
}

// FileInfo is FileStatus's answer.
type FileInfo struct {
	State   FileState
	Why     Reason    // for FileGone: the text's reason, or Live when a replacement dropped the file
	Holders []FileObs // dated answers for this message, by machine
}

// FileStatus reports what machine id can tell a reader about file hash of
// message msg.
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
				info.Why = Live // a replacement does not list it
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

// FileBytes returns the verified bytes of hash on machine id, if held.
func (w *World) FileBytes(id MachineID, hash string) (string, bool) {
	x := w.machines[id].st.files.held[hash]
	if x == nil {
		return "", false
	}
	return x.data, true
}

// HoldsAnyOf reports whether machine id holds anything of hash: bytes, a
// part, an agent's copy, a staged copy, or a file on disk.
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

// CopyFor reports whether agent on machine id has a copy of hash for msg.
func (w *World) CopyFor(id MachineID, agent string, msg RecordID, hash string) bool {
	_, ok := w.machines[id].st.files.copies[ckey{agent, msg, hash}]
	return ok
}

// ManifestOf returns machine id's file list for message msg's winning
// version, and whether it holds it.
func (w *World) ManifestOf(id MachineID, msg RecordID) ([]FileRef, bool) {
	m := w.machines[id]
	h := m.get(msg)
	if h == nil {
		return nil, false
	}
	return m.manifestOf(m.winner(h))
}

// TamperFiles makes servers pass bytes through fn: a member that serves
// wrong bytes (test hook).
func (w *World) TamperFiles(fn func(server MachineID, hash, data string) string) { w.tamperFile = fn }
