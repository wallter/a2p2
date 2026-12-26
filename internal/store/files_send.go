package store

import (
	"context"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

func (s *Store) CreateSendRequest(ctx context.Context, q Request, staged []StagedFile, pendingMax int) error {
	if q.Kind != RequestSendFiles || !validReqID(q.ID) {
		return ErrBadPath
	}
	var total int64
	for _, f := range staged {
		if !f.Kept {
			total += f.Size
		}
	}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := checkGen(tx, q.Room, 0); err != nil {
			return err
		}
		if err := checkOwnPending(tx, q.Room, pendingMax, q.Created); err != nil {
			return err
		}

		s.resMu.Lock()
		own := s.staging[q.ID].n
		s.resMu.Unlock()
		why, err := s.fits(tx, q.Room, total-own)
		if err != nil {
			return err
		}
		if why != nil {
			return why
		}
		return insertRequest(tx, q)
	})
	if err == nil {
		s.ReleaseStaging(q.ID)
	}
	return err
}

var ErrSendExpired = errors.New("files: the request expired before it was approved")

var ErrTooManyPending = errors.New("too many requests are waiting in this room")

type SendFiles struct {
	Request  string
	Room     string
	Manifest []byte
	Files    []StagedFile

	Clock func() time.Time

	Alone string
}

func (s *Store) WriteWithFiles(ctx context.Context, now time.Time, sf SendFiles, m core.Manifest,
	build func(*Reader) (*core.VerifiedRecord, error)) (*core.VerifiedRecord, error) {
	if !validReqID(sf.Request) || !validRoomID(sf.Room) {
		return nil, ErrBadPath
	}
	s.fileMu.Lock()
	defer s.fileMu.Unlock()

	if err := s.View(ctx, func(rd *Reader) error { return sendLive(rd.tx, sf, now) }); err != nil {
		return nil, err
	}
	msha := core.SHA384Hex(sf.Manifest)
	dir := s.abs("blobs/" + sf.Room)
	if err := s.mkdirSynced(dir); err != nil {
		return nil, fileErr("write", s.FileFault(err))
	}

	var wrote []putPath
	failed := func(err error) (*core.VerifiedRecord, error) {
		s.unpublish(context.WithoutCancel(ctx), sf.Room, wrote, now)
		return nil, err
	}
	wrote = append(wrote, s.willPut(sf.Room, msha, int64(len(sf.Manifest))))
	if err := s.putBlob(sf.Room, msha, func(w io.Writer) error { _, err := w.Write(sf.Manifest); return err }); err != nil {
		return failed(err)
	}
	for _, f := range sf.Files {
		if f.Kept {
			continue
		}

		wrote = append(wrote, s.willPut(sf.Room, f.SHA384, f.Size))
		if err := s.copyApproved(sf.Room, sf.Request, f.N, f.SHA384, f.Size); err != nil {
			return failed(err)
		}
	}
	if err := syncDir(dir); err != nil {
		return failed(fileErr("write", s.FileFault(err)))
	}
	var r *core.VerifiedRecord
	err := s.tx(ctx, func(tx *sql.Tx) error {

		if err := sendLive(tx, sf, now); err != nil {
			return err
		}
		var err error
		if r, err = build(&Reader{tx: tx}); err != nil {
			return err
		}
		if r == nil || r.ID() == "" {
			return ErrUnverified
		}
		out, err := place(tx, r, PutOpts{Now: now, MayRead: true})
		if err != nil {
			return err
		}
		if out != OutcomeStored {
			return &NotPlaced{out}
		}
		f := r.Fields()
		msg := r.ID()
		if f.Kind == core.KindReplace {
			msg = f.Ref
		}
		if err := holdTx(tx, sf.Room, msha, msg, HowSent, int64(len(sf.Manifest))); err != nil {
			return err
		}
		for _, x := range sf.Files {
			if err := holdTx(tx, sf.Room, x.SHA384, msg, HowSent, x.Size); err != nil {
				return err
			}
		}
		if err := listTx(tx, sf.Room, msg, msha, m); err != nil {
			return err
		}
		res, err := tx.Exec(`UPDATE requests SET state = ?, decided_at = ?, entries = ?, allowed_by = ?, `+draftDone+` WHERE id = ? AND state = ?`,
			RequestApproved, ms(now), r.ID(), sf.Alone, sf.Request, RequestPending)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
		return trash(tx, stageDirRel(sf.Request), "stage", "", sf.Request, "", 0, "", now)
	})
	if err != nil {
		return failed(err)
	}
	s.runTrashLocked(ctx, false)
	return r, nil
}

func sendLive(tx *sql.Tx, sf SendFiles, now time.Time) error {
	at := now
	if sf.Clock != nil {
		at = sf.Clock()
	}
	var created int64
	var state string
	if err := tx.QueryRow(`SELECT created_at, state FROM requests WHERE id = ?`, sf.Request).Scan(&created, &state); err != nil {
		return ErrNotFound
	}
	if state != RequestPending {
		return ErrNotFound
	}
	if !at.Before(fromMS(created).Add(core.StagingLife)) {
		return ErrSendExpired
	}
	return nil
}

type putPath struct {
	sha   string
	size  int64
	fresh bool
}

func (s *Store) willPut(room, sha string, size int64) putPath {
	_, err := os.Lstat(s.blobPath(room, sha))
	return putPath{sha: sha, size: size, fresh: errors.Is(err, fs.ErrNotExist)}
}

func (s *Store) unpublish(ctx context.Context, room string, ps []putPath, now time.Time) {
	if len(ps) == 0 {
		return
	}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		for _, p := range ps {
			if err := trash(tx, blobRel(room, p.sha), "blob", room, "", p.sha, p.size, "", now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		for _, p := range ps {
			if p.fresh {
				_ = os.Remove(s.blobPath(room, p.sha))
			}
		}
		_ = syncDir(s.abs("blobs/" + room))
		return
	}
	s.runTrashLocked(ctx, false)
}

var ErrStagingChanged = &FileError{Op: "read", Code: "changed"}

func (s *Store) copyApproved(room, req string, idx int, sha string, size int64) error {
	in, err := s.openStoreLeaf(false, os.O_RDONLY, 0, "blobs", ".staging", req, strconv.Itoa(idx))
	if err != nil {
		return ErrStagingChanged
	}
	defer in.Close()
	if done, err := s.linkApproved(in, room, req, idx, sha, size); done || err != nil {
		return fileErr("write", s.FileFault(err))
	}
	dst := s.blobPath(room, sha)
	tmp := filepath.Join(filepath.Dir(dst), tmpName())
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fileErr("write", s.FileFault(err))
	}
	h := sha512.New384()
	n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(in, size+1))
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && (n != size || hex.EncodeToString(h.Sum(nil)) != sha) {
		err = ErrStagingChanged
	}
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return fileErr("write", s.FileFault(err))
}

func (s *Store) putBlob(room, sha string, write func(io.Writer) error) error {
	dst := s.blobPath(room, sha)
	if s.blobVerified(room, sha, -1) {
		return nil
	}
	tmp := filepath.Join(filepath.Dir(dst), tmpName())
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fileErr("write", s.FileFault(err))
	}
	err = write(f)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return fileErr("write", s.FileFault(err))
}

func (s *Store) DecideSend(ctx context.Context, id, state, reason string, now time.Time) error {
	if state != RequestDeclined && state != RequestFailed {
		return errors.New("DecideSend records only declined or failed")
	}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE requests SET state = ?, reason = ?, decided_at = ?, `+draftDone+` WHERE id = ? AND state = ? AND kind = ?`,
			state, reason, ms(now), id, RequestPending, RequestSendFiles)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
		stRoom, stSize := stageSize(tx, id)
		return trash(tx, stageDirRel(id), "stage", stRoom, id, "", stSize, "", now)
	})
	if err == nil {
		s.RunTrash(ctx)
	}
	return err
}
