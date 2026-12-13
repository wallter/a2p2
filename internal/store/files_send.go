package store

// Sends with files: the request a person decides, the write that stores
// its record, and what approval and refusal do to its bytes.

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
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// CreateSendRequest stores a request to send files, with its draft and
// terms, after its files are staged: the staging is the row's, and a
// start removes staging no pending request names. The budget is checked
// in the same transaction.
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
		if err := checkOwnPending(tx, q.Room, pendingMax); err != nil {
			return err
		}
		// this request's own staging reservation is replaced by its draft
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

// ErrSendExpired: the send waited longer than StagingLife for a person.
var ErrSendExpired = errors.New("files: the request expired before it was approved")

// ErrTooManyPending: too many requests wait in the room.
var ErrTooManyPending = errors.New("too many requests are waiting in this room")

// SendFiles is what a send's approval stores with its record (PROTOCOL
// 10.8): the manifest's bytes, and the staged or kept files.
type SendFiles struct {
	Request  string
	Room     string
	Manifest []byte
	Files    []StagedFile
	// Clock is read inside the transaction that publishes, for the
	// request's expiry [B6]; nil uses the time WriteWithFiles was given.
	Clock func() time.Time
	// Alone is the label of the agent whose send goes out with nobody
	// asked (D102), kept as the request's AllowedBy; "" when a person
	// approved.
	Alone string
}

// WriteWithFiles is Write for a send with files [F10]. Under fileMu, the
// manifest and every staged file are put at the room's blob paths (linked
// from staging, or copied), synced with their directory; then one
// transaction builds and places the record, records the manifest and the
// files as held for the message (sent), the manifest's list, and the
// request approved with the record as its effect, and queues the staging
// for deletion. If the record is not stored, the request still waits and
// a start removes the blobs no row names. msgOf returns the message the
// record is for (itself, or the message it replaces).
func (s *Store) WriteWithFiles(ctx context.Context, now time.Time, sf SendFiles, m core.Manifest,
	build func(*Reader) (*core.VerifiedRecord, error)) (*core.VerifiedRecord, error) {
	if !validReqID(sf.Request) || !validRoomID(sf.Room) {
		return nil, ErrBadPath
	}
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	// A request that has expired copies nothing: its expiry is checked by
	// the store's clock before a byte is put in place, and again in the
	// transaction that publishes [F3].
	if err := s.View(ctx, func(rd *Reader) error { return sendLive(rd.tx, sf, now) }); err != nil {
		return nil, err
	}
	msha := core.SHA384Hex(sf.Manifest)
	dir := s.abs("blobs/" + sf.Room)
	if err := s.mkdirSynced(dir); err != nil { // each new directory synced into its parent [B5]
		return nil, fileErr("write", err) // an operation and a code, never a path [S3]
	}
	// Every blob path this publication may write, and whether it held
	// nothing before: if the publication fails they go in the same step
	// (failed), counted against the budget until removed [L3].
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
		// A fresh private copy, hashed as it is written, put in place only
		// if its size and digest are the approved ones; staging is read
		// once, here, and never linked [fix-files-b 3].
		wrote = append(wrote, s.willPut(sf.Room, f.SHA384, f.Size))
		if err := s.copyApproved(sf.Room, stageRel(sf.Request, f.N), f.SHA384, f.Size); err != nil {
			return failed(err)
		}
	}
	if err := syncDir(dir); err != nil {
		return failed(fileErr("write", err))
	}
	var r *core.VerifiedRecord
	err := s.tx(ctx, func(tx *sql.Tx) error {
		// the request's expiry, by the clock read in the transaction that
		// publishes, after the bytes were put in place [B6]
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
		if err := markRelay(tx, r); err != nil {
			return err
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

// sendLive says whether sf's request still waits and has not expired, by
// sf.Clock read now (or now): ErrNotFound if it no longer waits,
// ErrSendExpired if it is past its life.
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

// putPath is a blob path a publication writes: fresh if nothing was there.
type putPath struct {
	sha   string
	size  int64
	fresh bool
}

func (s *Store) willPut(room, sha string, size int64) putPath {
	_, err := os.Lstat(s.blobPath(room, sha))
	return putPath{sha: sha, size: size, fresh: errors.Is(err, fs.ErrNotExist)}
}

// unpublish undoes the blobs a publication that failed put in place; the
// caller holds fileMu, so no other writer of a blob runs meanwhile. They
// are queued for deletion in one transaction with their sizes, which
// count against the room's budget until they are removed (usageSQL), and
// the queue is run: a path a live row names is kept, as always. If the
// queue cannot be written, the paths that held nothing before are removed
// at once: no row can name bytes this publication alone put there.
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

// putBlob writes a blob under a temporary name, syncs it and renames it
// into place; the caller holds fileMu and syncs the directory.
// ErrStagingChanged: a staged file no longer has the size and digest a
// person approved; nothing is published.
var ErrStagingChanged = &FileError{Op: "read", Code: "changed"}

// copyApproved copies the staged file rel into a temporary file beside the
// room's blob for sha, hashing while it copies, and renames it into place
// only if exactly size bytes with digest sha were copied.
func (s *Store) copyApproved(room, rel, sha string, size int64) error {
	in, err := os.OpenFile(s.abs(rel), os.O_RDONLY|oNoFollow, 0)
	if err != nil {
		return ErrStagingChanged
	}
	defer in.Close()
	dst := s.blobPath(room, sha)
	tmp := filepath.Join(filepath.Dir(dst), tmpName())
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fileErr("write", err)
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
	return fileErr("write", err)
}

// putBlob writes bytes sha of room with write, unless the file at the
// blob's path already hashes to sha: a file there that does not is
// replaced, never adopted [K2]. Its errors name no path [S3].
func (s *Store) putBlob(room, sha string, write func(io.Writer) error) error {
	dst := s.blobPath(room, sha)
	if blobVerified(dst, sha, -1) {
		return nil
	}
	tmp := filepath.Join(filepath.Dir(dst), tmpName())
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fileErr("write", err)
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
	return fileErr("write", err)
}

// DecideSend records a pending send as declined or failed and queues its
// staging for deletion [F6].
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
