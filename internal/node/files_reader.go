package node

import "github.com/wallter/a2p2/internal/store"

type EntryFile struct {
	SHA384 string `json:"sha384"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Type   string `json:"type,omitempty"`
	State  string `json:"state"`
}

const (
	FileStateHere        = "here"
	FileStateNotFetched  = "not_fetched"
	FileStatePartial     = "partial"
	FileStateComing      = "coming"
	FileStateUnavailable = "unavailable"
)

const (
	FilesNoteInvalid     = "invalid file list"
	FilesNoteUnavailable = "file list unavailable"
)

// listState reports whether the file list of a version is still to come, or
// why it cannot be shown.
func (v *roomView) listState(ver *rec) (note string, pending bool) {
	if ver == nil || ver.f.Files == "" {
		return "", false
	}
	l, bad, err := v.rd.FileList(v.room, ver.id)
	if err != nil {
		return "", true
	}
	if bad {
		switch l.State {
		case store.ListInvalid:
			return FilesNoteInvalid, false
		case store.ListUnavailable:
			return FilesNoteUnavailable, false
		}
	}
	_, ok, err := v.rd.FileSet(v.room, ver.id)
	return "", err != nil || !ok
}

func (v *roomView) fileState(e *Entry, ver *rec) {
	if ver == nil || ver.f.Files == "" {
		return
	}
	if e.FilesNote, e.FilesPending = v.listState(ver); e.FilesNote != "" || e.FilesPending {
		return
	}
	items, err := v.rd.FileItems(v.room, ver.id)
	if err != nil {
		e.FilesPending = true
		return
	}
	for _, it := range items {
		ef := EntryFile{SHA384: it.SHA384, Name: it.Name, Size: it.Size, Type: it.Type, State: itemState(v.rd, v.room, e.ID, it.SHA384)}
		e.Files = append(e.Files, ef)
	}
}

func itemState(rd *store.Reader, room, msg, sha string) string {
	how, _ := rd.HeldFor(room, sha, msg)
	_, part, _ := rd.FilePart(room, msg, sha)
	w, want, _ := rd.FileWant(room, msg, sha)
	switch {
	case how != "":
		return FileStateHere
	case part:
		return FileStatePartial
	case want && w.Lapsed.IsZero():
		return FileStateComing
	case want:
		return FileStateUnavailable
	}
	return FileStateNotFetched
}
