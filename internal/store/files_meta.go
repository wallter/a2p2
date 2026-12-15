package store

// Attachment metadata, budgets, room settings, observations, holds and cleanup.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// ---- room settings ----

// FileMode returns the room's setting (carry unless set).
func (rd *Reader) FileMode(room string) (string, error) {
	var m string
	err := rd.tx.QueryRow(`SELECT mode FROM room_files WHERE room = ?`, room).Scan(&m)
	if errors.Is(err, sql.ErrNoRows) {
		return FilesCarry, nil
	}
	return m, err
}

// SetFileMode sets the room's setting for files.
func (s *Store) SetFileMode(ctx context.Context, room, mode string, now time.Time) error {
	if mode != FilesOff && mode != FilesCarry && mode != FilesKeep {
		return errors.New("files: the setting is off, carry or keep")
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := checkGen(tx, room, 0); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO room_files (room, mode, decided_at) VALUES (?,?,?)
			ON CONFLICT (room) DO UPDATE SET mode = excluded.mode, decided_at = excluded.decided_at`, room, mode, ms(now))
		return err
	})
}

// SetFilesAsk sets whether the person is asked before agents here send
// files into room (D102).
func (s *Store) SetFilesAsk(ctx context.Context, room string, ask bool, now time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := checkGen(tx, room, 0); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO room_files (room, mode, ask, decided_at) VALUES (?,?,?,?)
			ON CONFLICT (room) DO UPDATE SET ask = excluded.ask, decided_at = excluded.decided_at`, room, FilesCarry, ask, ms(now))
		return err
	})
}

// FilesAsk reports whether the person is asked before agents here send
// files into room.
func (rd *Reader) FilesAsk(room string) (ask bool, err error) {
	err = rd.tx.QueryRow(`SELECT ask FROM room_files WHERE room = ?`, room).Scan(&ask)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return ask, err
}

// ---- observations ----

// FileObs returns the dated answers about sha for msg, by peer.
func (rd *Reader) FileObs(room, msg, sha string) ([]FileObs, error) {
	rows, err := rd.tx.Query(`SELECT peer, answer, at FROM file_obs WHERE room = ? AND msg = ? AND sha256 = ? ORDER BY peer`, room, msg, sha)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FileObs
	for rows.Next() {
		var o FileObs
		var at int64
		if err := rows.Scan(&o.Peer, &o.Answer, &at); err != nil {
			return nil, err
		}
		o.At = fromMS(at)
		out = append(out, o)
	}
	return out, rows.Err()
}

// NoteFileObs records a peer's dated answer about sha for msg.
func (s *Store) NoteFileObs(ctx context.Context, room, msg, sha, peer, answer string, at time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO file_obs (room, msg, sha256, peer, answer, at) VALUES (?,?,?,?,?,?)
			ON CONFLICT (room, msg, sha256, peer) DO UPDATE SET answer = excluded.answer, at = excluded.at`,
			room, msg, sha, peer, answer, ms(at))
		return err
	})
}

// ---- holding and opening blobs ----

// holdTx records bytes sha (on disk at its blob path) as held for msg.
func holdTx(tx *sql.Tx, room, sha, msg, how string, size int64) error {
	if _, err := tx.Exec(`INSERT INTO files (room, sha256, size, state) VALUES (?,?,?,'held') ON CONFLICT DO NOTHING`,
		room, sha, size); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO file_for (room, sha256, msg, how) VALUES (?,?,?,?)
		ON CONFLICT (room, sha256, msg) DO UPDATE SET how = excluded.how WHERE file_for.how = 'local'`, room, sha, msg, how); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM file_trash WHERE path = ?`, blobRel(room, sha)); err != nil {
		return err
	}
	_, err := tx.Exec(`DELETE FROM file_wants WHERE room = ? AND msg = ? AND sha256 = ?`, room, msg, sha)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`DELETE FROM file_lists WHERE room = ?1 AND state != ?2 AND record IN (`+versionsSQL+`)`,
		room, ListInvalid, room, sha, msg)
	return err
}

// UseHeld records bytes already held in room for another message as
// usable for msg (how local, never served for it).
func (s *Store) UseHeld(ctx context.Context, room, sha, msg string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM files WHERE room = ? AND sha256 = ?`, room, sha).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		_, err := tx.Exec(`INSERT INTO file_for (room, sha256, msg, how) VALUES (?,?,?,?) ON CONFLICT DO NOTHING`,
			room, sha, msg, HowLocal)
		return err
	})
}

// OpenBlob opens verified bytes sha of room for reading.
func (s *Store) OpenBlob(room, sha string) (*os.File, error) {
	if !validRoomID(room) || !core.ValidSHA384(sha) {
		return nil, ErrBadPath
	}
	f, err := os.Open(s.blobPath(room, sha))
	if err != nil || !s.unverifiedHas(room, sha) {
		return f, err
	}
	// The last start could not examine it: hashed through the handle that
	// is served, before a byte is served, and only then trusted [W1].
	ok, err := handleHash(f, sha, -1)
	if err == nil && ok {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil || !ok {
		f.Close()
		return nil, errUnverifiedBlob
	}
	s.unverifiedClear(room, sha)
	return f, nil
}

// ---- usage and budgets ----

// FileUsage returns the bytes counted against the room's budget and the
// machine's [F7]: held, partial at its declared size, staged, copied, and
// reserved by wants with no part yet. A queued blob is queued with its
// size and counts until its file is known absent, and so does a queued
// part, copy or staged send of a decided request: an entry marked
// unlinked (removed where a directory cannot be synced, kept until a start
// sees it gone) counts nothing, and a run that cannot show it absent clears
// the mark (runTrashLocked). An empty room selects the whole machine.
func (rd *Reader) FileUsage(room string) (int64, int64, error) { return fileUsage(rd.tx, room) }

// FileBudgets returns the budgets in force.
func (s *Store) FileBudgets() (room, machine int64) { return s.budgets() }

// Keep the same charges for budget enforcement and the all-room view.
// UNION ALL preserves equal charges for distinct files and reservations.
const usageSQL = `
	SELECT room, size FROM files
	UNION ALL SELECT room, size FROM file_parts
	UNION ALL SELECT room, size FROM file_copies
	UNION ALL SELECT t.room, t.size FROM file_trash t WHERE t.size > 0 AND t.unlinked = 0
	  AND CASE t.kind
	    WHEN 'blob' THEN NOT EXISTS (SELECT 1 FROM files f WHERE f.room = t.room AND f.sha256 = t.sha256)
	    WHEN 'part' THEN NOT EXISTS (SELECT 1 FROM file_parts p WHERE p.room = t.room AND p.msg = t.msg AND p.sha256 = t.sha256)
	    WHEN 'copy' THEN NOT EXISTS (SELECT 1 FROM file_copies c WHERE c.room = t.room AND c.path = t.path)
	    WHEN 'stage' THEN NOT EXISTS (SELECT 1 FROM requests r WHERE r.id = t.msg AND r.state = 'pending')
	    ELSE 0 END
	UNION ALL SELECT w.room, w.size FROM file_wants w WHERE w.lapsed_at = 0
	  AND NOT EXISTS (SELECT 1 FROM file_parts p WHERE p.room = w.room AND p.msg = w.msg AND p.sha256 = w.sha256)
	  AND NOT EXISTS (SELECT 1 FROM file_trash t WHERE t.kind = 'part' AND t.room = w.room AND t.msg = w.msg AND t.sha256 = w.sha256
	    AND t.size > 0 AND t.unlinked = 0)`

func fileUsage(tx *sql.Tx, room string) (int64, int64, error) {
	var r, m int64
	const query = `SELECT coalesce(sum(size) FILTER (WHERE ?1 = '' OR room = ?1), 0),
		coalesce(sum(size), 0) FROM (` + usageSQL + `)`
	if err := tx.QueryRow(query, room).Scan(&r, &m); err != nil {
		return 0, 0, err
	}
	err := stagedUsage(tx, func(id string, size int64) {
		m += size
		if room == "" || id == room {
			r += size
		}
	})
	return r, m, err
}

// RoomFileStatus combines the room's file settings and budget charges.
type RoomFileStatus struct {
	Mode string
	Ask  bool
	Held int64
}

// FileStatus fills in the requested rooms and returns the total for the
// whole machine. Even rooms left with files awaiting deletion still count.
func (rd *Reader) FileStatus(rooms map[string]RoomFileStatus) (int64, error) {
	for id := range rooms {
		rooms[id] = RoomFileStatus{Mode: FilesCarry}
	}
	rows, err := rd.tx.Query(`SELECT room, mode, ask FROM room_files`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var v RoomFileStatus
		if err := rows.Scan(&id, &v.Mode, &v.Ask); err != nil {
			return 0, err
		}
		if _, ok := rooms[id]; ok {
			rooms[id] = v
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}

	var total int64
	add := func(id string, size int64) {
		total += size
		if v, ok := rooms[id]; ok {
			v.Held += size
			rooms[id] = v
		}
	}
	charges, err := rd.tx.Query(`SELECT room, sum(size) FROM (` + usageSQL + `) GROUP BY room`)
	if err != nil {
		return 0, err
	}
	defer charges.Close()
	for charges.Next() {
		var id string
		var size int64
		if err := charges.Scan(&id, &size); err != nil {
			return 0, err
		}
		add(id, size)
	}
	if err := charges.Err(); err != nil {
		return 0, err
	}
	err = stagedUsage(rd.tx, add)
	return total, err
}

// stagedUsage counts the staged bytes of pending sends.
func stagedUsage(tx *sql.Tx, add func(string, int64)) error {
	rows, err := tx.Query(`SELECT room, draft FROM requests WHERE kind = ? AND state = ?`, RequestSendFiles, RequestPending)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var rm, d string
		if err := rows.Scan(&rm, &d); err != nil {
			return err
		}
		var df draftFiles
		_ = json.Unmarshal([]byte(d), &df)
		for _, f := range df.Files {
			if f.Kept {
				continue
			}
			add(rm, f.Size)
		}
	}
	return rows.Err()
}

// fits says whether n more bytes fit both budgets, counting the
// reservations of requests still being staged; it returns the numbers of
// the refusal (a *NoSpaceError, nil when they fit).
func (s *Store) fits(tx *sql.Tx, room string, n int64) (*NoSpaceError, error) {
	r, m, err := fileUsage(tx, room)
	if err != nil {
		return nil, err
	}
	sr, sm := s.stagingHeld(room)
	br, bm := s.budgets()
	r, m = r+sr, m+sm
	if r+n <= br && m+n <= bm {
		return nil, nil
	}
	return &NoSpaceError{RoomUsed: r, RoomBudget: br, MachineUsed: m, MachineBudget: bm, Need: n}, nil
}

// ---- leaving a room and pruning file send requests ----

// draftDone takes the message's text out of the draft of a send that is
// decided: a withdrawal or the expiry of the message must leave no copy.
const draftDone = `draft = json_remove(draft, '$.text')`

// pruneSends removes the requests to send files decided Retention or more
// before now.
func pruneSends(tx *sql.Tx, now time.Time) error {
	_, err := tx.Exec(`DELETE FROM requests WHERE kind = ? AND state != ? AND decided_at <= ?`,
		RequestSendFiles, RequestPending, ms(now.Add(-Retention)))
	return err
}

// leaveFiles drops every file row of a room being left and queues its
// paths: nothing of it may be kept.
func leaveFiles(tx *sql.Tx, room string, now time.Time) error {
	for _, q := range []struct{ sql, kind string }{
		{`SELECT '', sha256, size, '', '' FROM files WHERE room = ?`, "blob"}, // counted until removed
		{`SELECT msg, sha256, size, '', '' FROM file_parts WHERE room = ?`, "part"},
		{`SELECT msg, sha256, size, path, ident FROM file_copies WHERE room = ?`, "copy"},
		{`SELECT id, '', 0, '', '' FROM requests WHERE room = ? AND kind = 'send_files' AND state = 'pending'`, "stage"},
	} {
		rows, err := tx.Query(q.sql, room)
		if err != nil {
			return err
		}
		var ts []trashRow
		for rows.Next() {
			var t trashRow
			if err := rows.Scan(&t.msg, &t.sha, &t.size, &t.path, &t.ident); err != nil {
				rows.Close()
				return err
			}
			ts = append(ts, t)
		}
		rows.Close()
		for _, t := range ts {
			rel := t.path
			switch q.kind {
			case "blob":
				rel = blobRel(room, t.sha)
			case "part":
				rel = partRel(room, t.msg, t.sha)
			case "stage":
				rel = stageDirRel(t.msg)
			}
			if q.kind == "stage" {
				_, t.size = stageSize(tx, t.msg)
			}
			if err := trash(tx, rel, q.kind, room, t.msg, t.sha, t.size, t.ident, now); err != nil {
				return err
			}
		}
	}
	for _, q := range []string{`DELETE FROM files WHERE room = ?`, `DELETE FROM file_parts WHERE room = ?`,
		`DELETE FROM file_for WHERE room = ?`, `DELETE FROM file_obs WHERE room = ?`, `DELETE FROM file_wants WHERE room = ?`,
		`DELETE FROM file_lists WHERE room = ?`, `DELETE FROM file_copies WHERE room = ?`, `DELETE FROM file_sets WHERE room = ?`,
		`DELETE FROM file_items WHERE room = ?`, `DELETE FROM room_files WHERE room = ?`} {
		if _, err := tx.Exec(q, room); err != nil {
			return err
		}
	}
	return nil
}
