package store

// Staging a send: copying and hashing the files of a request a person has
// not decided yet, and the budgets the staging holds.

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// Staged is a file staged for a send: copied and hashed from one handle.
type Staged struct {
	Path   string // as resolved from the opened file
	Size   int64
	SHA384 string
	Links  int // names the file has on disk, when more than one
}

// ErrNotRegular: the path, once opened, is not a regular file.
var ErrNotRegular = &FileError{Op: "stat", Code: "not_regular"}

// StageFile is OpenSource and StageSource for one path: what may be
// staged is the rule of OpenSource (files_source.go). Larger than max:
// ErrTooLarge, refused before a byte is written.
func (s *Store) StageFile(req string, n int, path string, max int64) (Staged, error) {
	if !validReqID(req) || n < 0 || n >= core.MaxFiles || !filepath.IsAbs(path) {
		return Staged{}, ErrBadPath
	}
	src, err := s.OpenSource(path)
	if err != nil {
		return Staged{}, err
	}
	defer src.Close()
	return s.StageSource(req, n, src, max)
}

// StageSource copies and hashes the opened source into
// blobs/.staging/<request>/<n>, synced before it returns, from the handle
// OpenSource opened: the bytes staged, shown and sent are the ones read
// from it. Larger than max: ErrTooLarge, refused before a byte is written.
func (s *Store) StageSource(req string, n int, src *Source, max int64) (Staged, error) {
	if !validReqID(req) || n < 0 || n >= core.MaxFiles || src == nil || src.f == nil {
		return Staged{}, ErrBadPath
	}
	if src.Size > max {
		return Staged{}, ErrTooLarge
	}
	staged, err := s.stageCopy(req, n, src.f, max)
	if err != nil {
		return Staged{}, err
	}
	staged.Path, staged.Links = src.Path, src.Links
	return staged, nil
}

// DropStaged removes staging file n of req: a file the send does not list
// after all (the same bytes as one before it). An error says the file may
// still be there, so the caller drops the whole staging of req.
func (s *Store) DropStaged(req string, n int) error {
	if !validReqID(req) || n < 0 || n >= core.MaxFiles {
		return ErrBadPath
	}
	if err := os.Remove(s.abs(stageRel(req, n))); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fileErr("remove", err)
	}
	return nil
}

// PendingFull reports whether room has max of this machine's own requests
// waiting: a send with files is refused for that before any path it names
// is touched (F35).
func (s *Store) PendingFull(ctx context.Context, room string, max int) (full bool, err error) {
	err = s.View(ctx, func(rd *Reader) error {
		switch err := checkOwnPending(rd.tx, room, max); {
		case errors.Is(err, ErrTooManyPending):
			full = true
		case err != nil:
			return err
		}
		return nil
	})
	return full, err
}

// stageOpened, in tests, runs after a source is opened.
var stageOpened func()

// stageCopy copies the opened source into staging file n of req, hashing
// as it copies.
func (s *Store) stageCopy(req string, n int, f *os.File, max int64) (Staged, error) {
	dir := s.abs(stageDirRel(req))
	if err := s.mkdirSynced(dir); err != nil { // each new directory synced into its parent [B5]
		return Staged{}, fileErr("write", err)
	}
	tmp := filepath.Join(dir, tmpName())
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return Staged{}, fileErr("write", err)
	}
	h := sha512.New384()
	size, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(f, max+1))
	if err == nil && size > max {
		err = ErrTooLarge
	}
	if err == nil && size == 0 {
		err = ErrEmptyFile
	}
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, s.abs(stageRel(req, n)))
	}
	if err == nil {
		err = syncDir(dir)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return Staged{}, fileErr("write", err)
	}
	return Staged{Size: size, SHA384: hex.EncodeToString(h.Sum(nil))}, nil
}

// ErrTooLarge: a file over the size limit.
var ErrTooLarge = &FileError{Op: "read", Code: "too_large"}

// ErrEmptyFile: an empty file is not sent.
var ErrEmptyFile = &FileError{Op: "read", Code: "empty"}

// ErrRemoteOrDevice: a path refused before any I/O (RemoteOrDevice).
var ErrRemoteOrDevice = &FileError{Op: "open", Code: "remote_or_device"}

// DropStaging removes the staging of a request that was never stored
// (refused before its row).
func (s *Store) DropStaging(req string) {
	if validReqID(req) {
		_ = os.RemoveAll(s.abs(stageDirRel(req)))
	}
}

// CheckStaged hashes staged file n of req again: what approval checks
// before sending [F6].
func (s *Store) CheckStaged(req string, n int, sha string, size int64) error {
	if !validReqID(req) {
		return ErrBadPath
	}
	p := s.abs(stageRel(req, n))
	st, err := os.Lstat(p)
	if err != nil || !st.Mode().IsRegular() || st.Size() != size {
		return ErrBadBytes
	}
	if got, err := fileSHA384(p); err != nil || got != sha {
		return ErrBadBytes
	}
	return nil
}

// StagedHead is the first bytes, at most max, of file n staged for request
// req.
func (s *Store) StagedHead(req string, n, max int) ([]byte, error) {
	if !validReqID(req) {
		return nil, ErrBadPath
	}
	f, err := os.Open(s.abs(stageRel(req, n)))
	if err != nil {
		return nil, fileErr("read", err)
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, int64(max)))
}

// ScanStaged streams the whole staged file n of req through match in slices of
// up to chunkSize new bytes, preserving overlap bytes from the previous chunk
// so multi-byte patterns straddling chunk boundaries still match. It stops
// early and returns true as soon as match returns true.
func (s *Store) ScanStaged(req string, n, chunkSize, overlap int, match func([]byte) bool) (bool, error) {
	if !validReqID(req) || chunkSize <= 0 || overlap < 0 {
		return false, ErrBadPath
	}
	f, err := os.Open(s.abs(stageRel(req, n)))
	if err != nil {
		return false, fileErr("read", err)
	}
	defer f.Close()
	buf := make([]byte, overlap+chunkSize)
	carry := 0
	for {
		nr, rerr := f.Read(buf[carry : carry+chunkSize])
		if nr > 0 {
			total := carry + nr
			if match(buf[:total]) {
				return true, nil
			}
			if overlap > 0 {
				if total > overlap {
					copy(buf[:overlap], buf[total-overlap:total])
					carry = overlap
				} else {
					carry = total
				}
			}
		}
		if rerr == io.EOF {
			return false, nil
		}
		if rerr != nil {
			return false, fileErr("read", rerr)
		}
	}
}

// ReserveStaging reserves n bytes of the room's and the machine's budget
// for request req before anything is copied (finding 9): reservations of
// requests still being staged count with the rows. The reservation ends
// with CreateSendRequest (the request's draft counts from then) or
// ReleaseStaging.
func (s *Store) ReserveStaging(ctx context.Context, room, req string, n int64) error {
	if !validReqID(req) || !validRoomID(room) || n < 0 {
		return ErrBadPath
	}
	s.stageMu.Lock()
	defer s.stageMu.Unlock()
	return s.View(ctx, func(rd *Reader) error {
		why, err := s.fits(rd.tx, room, n)
		if err != nil {
			return err
		}
		if why != nil {
			return why
		}
		s.resMu.Lock()
		defer s.resMu.Unlock()
		if s.staging == nil {
			s.staging = map[string]stageRes{}
		}
		s.staging[req] = stageRes{room: room, n: n}
		return nil
	})
}

// ReleaseStaging ends req's reservation.
func (s *Store) ReleaseStaging(req string) {
	s.resMu.Lock()
	defer s.resMu.Unlock()
	delete(s.staging, req)
}

type stageRes struct {
	room string
	n    int64
}

// stagingHeld is what reservations of requests being staged hold, in room
// and in all.
func (s *Store) stagingHeld(room string) (r, m int64) {
	s.resMu.Lock()
	defer s.resMu.Unlock()
	for _, x := range s.staging {
		m += x.n
		if x.room == room {
			r += x.n
		}
	}
	return r, m
}

// SendDraft is the stored draft of a send with files (requests.draft):
// what approval writes. The node fills it; the store reads what its rules
// need (the replaced message, its version then, and the files).
type SendDraft struct {
	Agent      string           `json:"agent"`
	Text       string           `json:"text"`
	To         []core.Addressee `json:"to,omitempty"`
	Everyone   bool             `json:"everyone,omitempty"`
	Parent     string           `json:"parent,omitempty"`
	AskHandled bool             `json:"ask_handled,omitempty"`
	Replaces   string           `json:"replaces,omitempty"`
	Base       string           `json:"base,omitempty"`    // the winning version of Replaces when the agent asked
	Members    int              `json:"members,omitempty"` // for everyone: the member count when the agent asked
	// MemberSet, for everyone, is the digest of the members' sorted keys
	// when the agent asked: the terms bind that set, not only its size [L2].
	MemberSet string      `json:"member_set,omitempty"`
	Files     []DraftFile `json:"files"`
	// Secret names the file that looks as if it held a secret: the person
	// is asked, and told why (D102).
	Secret string `json:"secret,omitempty"`
}

// DraftFile is one file of a draft: staged, or kept from the version
// replaced.
type DraftFile struct {
	StagedFile
	Path string `json:"path,omitempty"` // as resolved from the opened file, for the person
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
	// Links, when above one, is how many names the staged file had on
	// disk: the path shown is only one of them. A draft an older binary
	// wrote has none, and an older binary ignores it.
	Links int `json:"links,omitempty"`
}

// MarshalJSON keeps the draft's files flat.
func (d DraftFile) MarshalJSON() ([]byte, error) {
	type flat struct {
		N      int    `json:"n"`
		SHA384 string `json:"sha384"`
		Size   int64  `json:"size"`
		Kept   bool   `json:"kept,omitempty"`
		Path   string `json:"path,omitempty"`
		Name   string `json:"name"`
		Type   string `json:"type,omitempty"`
		Links  int    `json:"links,omitempty"`
	}
	return json.Marshal(flat{d.N, d.SHA384, d.Size, d.Kept, d.Path, d.Name, d.Type, d.Links})
}

// UnmarshalJSON reads the flat form.
func (d *DraftFile) UnmarshalJSON(b []byte) error {
	var f struct {
		N      int    `json:"n"`
		SHA384 string `json:"sha384"`
		Size   int64  `json:"size"`
		Kept   bool   `json:"kept"`
		Path   string `json:"path"`
		Name   string `json:"name"`
		Type   string `json:"type"`
		Links  int    `json:"links"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return err
	}
	*d = DraftFile{StagedFile: StagedFile{N: f.N, SHA384: f.SHA384, Size: f.Size, Kept: f.Kept}, Path: f.Path, Name: f.Name, Type: f.Type,
		Links: f.Links}
	return nil
}

// StillReplaceable is S3: the version a staged replacement was asked
// against is still the winning one, its text may be kept, and every file
// it keeps is listed by it and held here for the message.
func StillReplaceable(rd *Reader, room, self string, d SendDraft, now time.Time) (bool, error) {
	if d.Replaces == "" {
		return true, nil
	}
	mf, err := rd.MessageFiles(room, d.Replaces, self, now)
	if err != nil {
		return false, err
	}
	if mf.Gone || mf.Winner == nil || mf.Winner.ID != d.Base || !mf.Winner.Keep {
		return false, nil
	}
	for _, f := range d.Files {
		if !f.Kept {
			continue
		}
		_, isList, ok := mf.Listed(f.SHA384)
		how, err := rd.HeldFor(room, f.SHA384, d.Replaces)
		if err != nil {
			return false, err
		}
		if !ok || isList || how == "" || how == HowLocal {
			return false, nil
		}
	}
	return true, nil
}
