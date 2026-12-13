package store

// file_lists rows: the manifest a message commits to while it is not
// here, its states, and the list stored with a record.

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// FileList returns what is known of record's manifest while it is not here.
func (rd *Reader) FileList(room, record string) (FileList, bool, error) {
	var l FileList
	var next int64
	err := rd.tx.QueryRow(`SELECT state, fails, next_at FROM file_lists WHERE room = ? AND record = ?`, room, record).Scan(&l.State, &l.Fails, &next)
	if errors.Is(err, sql.ErrNoRows) {
		return FileList{}, false, nil
	}
	if next != 0 {
		l.Next = fromMS(next)
	}
	return l, err == nil, err
}

// ListFailed counts a failed answer for record's missing manifest: after
// ListTries it is unavailable. It is retried with backoff from
// ListRetryFirst, doubling to ListRetryMax, for as long as it is missing.
func (s *Store) ListFailed(ctx context.Context, room, record string, now time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var l FileList
		err := tx.QueryRow(`SELECT state, fails FROM file_lists WHERE room = ? AND record = ?`, room, record).Scan(&l.State, &l.Fails)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		case l.State == ListInvalid:
			return nil
		}
		l.Fails++
		l.State = ListTrying
		if l.Fails >= core.ListTries {
			l.State = ListUnavailable
		}
		wait := core.ListRetryFirst << min(l.Fails-1, 10)
		if wait > core.ListRetryMax {
			wait = core.ListRetryMax
		}
		_, err = tx.Exec(`INSERT INTO file_lists (room, record, state, fails, next_at) VALUES (?,?,?,?,?)
			ON CONFLICT (room, record) DO UPDATE SET state = excluded.state, fails = excluded.fails, next_at = excluded.next_at`,
			room, record, l.State, l.Fails, ms(now.Add(wait)))
		return err
	})
}

// MarkListInvalid records that the manifest sha, obtained for message msg,
// matched its hash and broke a rule: invalid for good for msg's versions
// that commit to it, with nothing it lists fetched.
func (s *Store) MarkListInvalid(ctx context.Context, room, msg, sha string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO file_lists (room, record, state) SELECT ?3, record, ?1 FROM (`+versionsSQL+`)
			WHERE true ON CONFLICT (room, record) DO UPDATE SET state = excluded.state`, ListInvalid, nil, room, sha, msg)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM file_wants WHERE room = ? AND msg = ? AND sha256 = ? AND list = 1`, room, msg, sha)
		return err
	})
}

// versionsSQL selects the versions of message ?5 in room ?3 that commit to
// manifest ?4: the message itself and its author's replacements. A manifest
// is bound to the message it was obtained for [B1]: these, and no other
// record with the same commitment, get its list.
const versionsSQL = `SELECT s.record FROM file_sets s JOIN records r ON r.room = s.room AND r.id = s.record
	WHERE s.room = ?3 AND s.manifest = ?4 AND (r.id = ?5 AND r.kind = 'message' OR r.kind = 'replace' AND r.ref = ?5
	  AND r.author = (SELECT author FROM records WHERE room = ?3 AND id = ?5 AND kind = 'message'))`

// listTx records manifest m (bytes sha, verified and valid, obtained for
// message msg) as the list of msg's versions that commit to it, and of no
// other record: another message that copies the commitment gets nothing
// from it [B1].
func listTx(tx *sql.Tx, room, msg, sha string, m core.Manifest) error {
	rows, err := tx.Query(`SELECT record FROM file_sets WHERE room = ?1 AND ok = 0 AND record IN (`+versionsSQL+`)`,
		room, nil, room, sha, msg)
	if err != nil {
		return err
	}
	var recs []string
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			rows.Close()
			return err
		}
		recs = append(recs, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range recs {
		for i, f := range m.Files {
			if _, err := tx.Exec(`INSERT INTO file_items (room, record, n, sha256, name, size, type) VALUES (?,?,?,?,?,?,?)
				ON CONFLICT DO NOTHING`, room, r, i, f.SHA384, f.Name, f.Size, f.Type); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE file_sets SET ok = 1 WHERE room = ? AND record = ?`, room, r); err != nil {
			return err
		}
	}
	return nil
}

// fileSetTx records, when a record with files is stored, the manifest it
// commits to. Its list is pending until the manifest is obtained for its
// own message: a list verified for another record is never copied, even
// with the same commitment [B1].
func fileSetTx(tx *sql.Tx, room, record, manifest string) error {
	_, err := tx.Exec(`INSERT INTO file_sets (room, record, manifest) VALUES (?,?,?) ON CONFLICT DO NOTHING`,
		room, record, manifest)
	return err
}
