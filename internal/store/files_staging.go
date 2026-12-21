package store

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

type Staged struct {
	Path   string
	Size   int64
	SHA384 string
	Links  int
}

var ErrNotRegular = &FileError{Op: "stat", Code: "not_regular"}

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

func (s *Store) DropStaged(req string, n int) error {
	if !validReqID(req) || n < 0 || n >= core.MaxFiles {
		return ErrBadPath
	}
	if err := os.Remove(s.abs(stageRel(req, n))); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fileErr("remove", err)
	}
	return nil
}

func (s *Store) PendingFull(ctx context.Context, room string, max int, now time.Time) (full bool, err error) {
	err = s.View(ctx, func(rd *Reader) error {
		switch err := checkOwnPending(rd.tx, room, max, now); {
		case errors.Is(err, ErrTooManyPending):
			full = true
		case err != nil:
			return err
		}
		return nil
	})
	return full, err
}

var stageOpened func()

func (s *Store) stageCopy(req string, n int, f *os.File, max int64) (Staged, error) {
	dir := s.abs(stageDirRel(req))
	if err := s.mkdirSynced(dir); err != nil {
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

var ErrTooLarge = &FileError{Op: "read", Code: "too_large"}

var ErrEmptyFile = &FileError{Op: "read", Code: "empty"}

var ErrRemoteOrDevice = &FileError{Op: "open", Code: "remote_or_device"}

func (s *Store) DropStaging(req string) {
	if validReqID(req) {
		_ = os.RemoveAll(s.abs(stageDirRel(req)))
	}
}

func (s *Store) CheckStaged(req string, n int, sha string, size int64) error {
	if !validReqID(req) {
		return ErrBadPath
	}
	f, err := s.openStoreLeaf(false, os.O_RDONLY, 0, "blobs", ".staging", req, strconv.Itoa(n))
	if err != nil {
		return ErrBadBytes
	}
	defer f.Close()
	if !handleHashes(f, sha, size) {
		return ErrBadBytes
	}
	return nil
}

func (s *Store) StagedHead(req string, n, max int) ([]byte, error) {
	if !validReqID(req) {
		return nil, ErrBadPath
	}
	f, err := s.openStoreLeaf(false, os.O_RDONLY, 0, "blobs", ".staging", req, strconv.Itoa(n))
	if err != nil {
		return nil, fileErr("read", err)
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, int64(max)))
}

func (s *Store) ScanStaged(req string, n, chunkSize, overlap int, match func([]byte) bool) (bool, error) {
	if !validReqID(req) || chunkSize <= 0 || overlap < 0 {
		return false, ErrBadPath
	}
	f, err := s.openStoreLeaf(false, os.O_RDONLY, 0, "blobs", ".staging", req, strconv.Itoa(n))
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

func (s *Store) ReleaseStaging(req string) {
	s.resMu.Lock()
	defer s.resMu.Unlock()
	delete(s.staging, req)
}

type stageRes struct {
	room string
	n    int64
}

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

type SendDraft struct {
	Agent      string           `json:"agent"`
	Text       string           `json:"text"`
	To         []core.Addressee `json:"to,omitempty"`
	Everyone   bool             `json:"everyone,omitempty"`
	Parent     string           `json:"parent,omitempty"`
	AskHandled bool             `json:"ask_handled,omitempty"`
	Replaces   string           `json:"replaces,omitempty"`
	Base       string           `json:"base,omitempty"`
	Members    int              `json:"members,omitempty"`

	MemberSet string      `json:"member_set,omitempty"`
	Files     []DraftFile `json:"files"`

	Secret string `json:"secret,omitempty"`
}

type DraftFile struct {
	StagedFile
	Path string `json:"path,omitempty"`
	Name string `json:"name"`
	Type string `json:"type,omitempty"`

	Links int `json:"links,omitempty"`
}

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
