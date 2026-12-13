package store

// What files take on this machine and the budgets that count them: the
// SQL behind the room's and the machine's limits.

import (
	"database/sql"
	"encoding/json"
)

// FileUsage returns the bytes counted against the room's budget and the
// machine's [F7]: held, partial at its declared size, staged, copied, and
// reserved by wants with no part yet. A queued blob is queued with its
// size and counts until its file is known absent, and so does a queued
// part, copy or staged send of a decided request: an entry marked
// unlinked (removed where a directory cannot be synced, kept until a start
// sees it gone) counts nothing, and a run that cannot show it absent clears
// the mark (runTrashLocked).
func (rd *Reader) FileUsage(room string) (int64, int64, error) { return fileUsage(rd.tx, room) }

// FileBudgets returns the budgets in force.
func (s *Store) FileBudgets() (room, machine int64) { return s.budgets() }

const usageSQL = `SELECT
	(SELECT coalesce(sum(size), 0) FROM files WHERE ?1 = '' OR room = ?1) +
	(SELECT coalesce(sum(size), 0) FROM file_parts WHERE ?1 = '' OR room = ?1) +
	(SELECT coalesce(sum(size), 0) FROM file_copies WHERE ?1 = '' OR room = ?1) +
	(SELECT coalesce(sum(t.size), 0) FROM file_trash t WHERE t.size > 0 AND t.unlinked = 0 AND (?1 = '' OR t.room = ?1)
	  AND CASE t.kind
	    WHEN 'blob' THEN NOT EXISTS (SELECT 1 FROM files f WHERE f.room = t.room AND f.sha256 = t.sha256)
	    WHEN 'part' THEN NOT EXISTS (SELECT 1 FROM file_parts p WHERE p.room = t.room AND p.msg = t.msg AND p.sha256 = t.sha256)
	    WHEN 'copy' THEN NOT EXISTS (SELECT 1 FROM file_copies c WHERE c.room = t.room AND c.path = t.path)
	    WHEN 'stage' THEN NOT EXISTS (SELECT 1 FROM requests r WHERE r.id = t.msg AND r.state = 'pending')
	    ELSE 0 END) +
	(SELECT coalesce(sum(w.size), 0) FROM file_wants w WHERE (?1 = '' OR w.room = ?1) AND w.lapsed_at = 0
	  AND NOT EXISTS (SELECT 1 FROM file_parts p WHERE p.room = w.room AND p.msg = w.msg AND p.sha256 = w.sha256)
	  AND NOT EXISTS (SELECT 1 FROM file_trash t WHERE t.kind = 'part' AND t.room = w.room AND t.msg = w.msg AND t.sha256 = w.sha256
	    AND t.size > 0 AND t.unlinked = 0))`

func fileUsage(tx *sql.Tx, room string) (int64, int64, error) {
	var r, m int64
	if err := tx.QueryRow(usageSQL, room).Scan(&r); err != nil {
		return 0, 0, err
	}
	if err := tx.QueryRow(usageSQL, "").Scan(&m); err != nil {
		return 0, 0, err
	}
	sr, sm, err := stagedUsage(tx, room)
	return r + sr, m + sm, err
}

// stagedUsage counts the staged bytes of pending sends.
func stagedUsage(tx *sql.Tx, room string) (int64, int64, error) {
	rows, err := tx.Query(`SELECT room, draft FROM requests WHERE kind = ? AND state = ?`, RequestSendFiles, RequestPending)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	var r, m int64
	for rows.Next() {
		var rm, d string
		if err := rows.Scan(&rm, &d); err != nil {
			return 0, 0, err
		}
		var df draftFiles
		_ = json.Unmarshal([]byte(d), &df)
		for _, f := range df.Files {
			if f.Kept {
				continue
			}
			m += f.Size
			if rm == room {
				r += f.Size
			}
		}
	}
	return r, m, rows.Err()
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
