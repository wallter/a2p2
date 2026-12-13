package store

// The Reader's file questions: what bytes and files a message holds here,
// its wants and its copies.

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/wallter/a2p2/internal/core"
)

// FileSet returns the manifest hash a record commits to, and whether its
// list is here and valid.
func (rd *Reader) FileSet(room, record string) (manifest string, ok bool, err error) {
	err = rd.tx.QueryRow(`SELECT manifest, ok FROM file_sets WHERE room = ? AND record = ?`, room, record).Scan(&manifest, &ok)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return manifest, ok, err
}

// FileItems returns the files a record's verified list names, in order.
func (rd *Reader) FileItems(room, record string) ([]core.FileRef, error) {
	rows, err := rd.tx.Query(`SELECT sha256, name, size, type FROM file_items WHERE room = ? AND record = ? ORDER BY n`, room, record)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []core.FileRef
	for rows.Next() {
		var f core.FileRef
		if err := rows.Scan(&f.SHA384, &f.Name, &f.Size, &f.Type); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// HeldFor says how bytes sha are held for message msg ("" if not).
func (rd *Reader) HeldFor(room, sha, msg string) (string, error) {
	var how string
	err := rd.tx.QueryRow(`SELECT how FROM file_for WHERE room = ? AND sha256 = ? AND msg = ?`, room, sha, msg).Scan(&how)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return how, err
}

// HeldForAny reports whether anything is held, partial or copied for msg
// and sha: what the pending clause of F1 keeps.
func (rd *Reader) HeldForAny(room, msg, sha string) (bool, error) {
	var n int
	err := rd.tx.QueryRow(`SELECT (SELECT count(*) FROM file_for WHERE room = ?1 AND msg = ?2 AND sha256 = ?3)
		+ (SELECT count(*) FROM file_parts WHERE room = ?1 AND msg = ?2 AND sha256 = ?3)
		+ (SELECT count(*) FROM file_copies WHERE room = ?1 AND msg = ?2 AND sha256 = ?3)`, room, msg, sha).Scan(&n)
	return n > 0, err
}

// Held returns the size of verified bytes sha held in room.
func (rd *Reader) Held(room, sha string) (int64, bool, error) {
	var n int64
	err := rd.tx.QueryRow(`SELECT size FROM files WHERE room = ? AND sha256 = ?`, room, sha).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return n, err == nil, err
}

// FilePart returns the download in progress of sha for msg.
func (rd *Reader) FilePart(room, msg, sha string) (FilePart, bool, error) {
	p := FilePart{Room: room, Msg: msg, SHA384: sha}
	err := rd.tx.QueryRow(`SELECT size, have FROM file_parts WHERE room = ? AND msg = ? AND sha256 = ?`, room, msg, sha).Scan(&p.Size, &p.Have)
	if errors.Is(err, sql.ErrNoRows) {
		return FilePart{}, false, nil
	}
	return p, err == nil, err
}

const wantCols = `room, msg, version, sha256, author, size, list, at, tries, lapsed_at, sent_at`

func scanWant(sc interface{ Scan(...any) error }) (FileWant, error) {
	var w FileWant
	var at, lapsed, sent int64
	if err := sc.Scan(&w.Room, &w.Msg, &w.Version, &w.SHA384, &w.Author, &w.Size, &w.List, &at, &w.Tries, &lapsed, &sent); err != nil {
		return FileWant{}, err
	}
	w.At = fromMS(at)
	if lapsed != 0 {
		w.Lapsed = fromMS(lapsed)
	}
	if sent != 0 {
		w.Sent = fromMS(sent)
	}
	return w, nil
}

// FileWant returns the want or carry job for sha of msg, lapsed or not.
func (rd *Reader) FileWant(room, msg, sha string) (FileWant, bool, error) {
	w, err := scanWant(rd.tx.QueryRow(`SELECT `+wantCols+` FROM file_wants WHERE room = ? AND msg = ? AND sha256 = ?`, room, msg, sha))
	if errors.Is(err, sql.ErrNoRows) {
		return FileWant{}, false, nil
	}
	return w, err == nil, err
}

// FileWants returns the room's wants that live, oldest first.
func (rd *Reader) FileWants(room string) ([]FileWant, error) {
	rows, err := rd.tx.Query(`SELECT `+wantCols+` FROM file_wants WHERE room = ? AND lapsed_at = 0 ORDER BY list DESC, at, msg, sha256`, room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FileWant
	for rows.Next() {
		w, err := scanWant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// FileCopy returns the copy of sha for msg written for agent, if done.
func (rd *Reader) FileCopy(room, msg, sha, agent string) (FileCopy, bool, error) {
	c := FileCopy{Room: room, Msg: msg, SHA384: sha, Agent: agent}
	err := rd.tx.QueryRow(`SELECT path, state, size FROM file_copies WHERE room = ? AND msg = ? AND sha256 = ? AND agent = ?
		AND state = 'done' LIMIT 1`, room, msg, sha, agent).Scan(&c.Path, &c.State, &c.Size)
	if errors.Is(err, sql.ErrNoRows) {
		return FileCopy{}, false, nil
	}
	return c, err == nil, err
}

// FileRooms lists the rooms that have any file row or pending send.
func (s *Store) FileRooms(ctx context.Context) ([]string, error) {
	var out []string
	err := s.View(ctx, func(rd *Reader) error {
		rows, err := rd.tx.Query(`SELECT room FROM file_for UNION SELECT room FROM file_parts UNION SELECT room FROM file_copies
			UNION SELECT room FROM file_wants UNION SELECT room FROM file_obs UNION SELECT room FROM file_lists
			UNION SELECT room FROM requests WHERE kind = ? AND state = ?`, RequestSendFiles, RequestPending)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r string
			if err := rows.Scan(&r); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	slices.Sort(out)
	return out, err
}

// FileRecord is a version that commits to a manifest, and its message.
type FileRecord struct {
	Record, Msg, Manifest string
	OK                    bool // the manifest is here and its items stored
}

// FileRecords lists room's versions that commit to a manifest.
func (rd *Reader) FileRecords(room string) ([]FileRecord, error) {
	rows, err := rd.tx.Query(`SELECT f.record, f.manifest, f.ok, r.kind, r.ref FROM file_sets f
		JOIN records r ON r.room = f.room AND r.id = f.record WHERE f.room = ? ORDER BY f.record`, room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FileRecord
	for rows.Next() {
		var fr FileRecord
		var kind, ref string
		if err := rows.Scan(&fr.Record, &fr.Manifest, &fr.OK, &kind, &ref); err != nil {
			return nil, err
		}
		fr.Msg = fr.Record
		if kind == string(core.KindReplace) {
			fr.Msg = ref
		}
		out = append(out, fr)
	}
	return out, rows.Err()
}

// MessagesListing lists the messages of room with a version that commits
// to sha as its manifest or lists it.
func (rd *Reader) MessagesListing(room, sha string) ([]string, error) {
	rows, err := rd.tx.Query(`SELECT DISTINCT CASE r.kind WHEN ?3 THEN r.ref ELSE r.id END FROM records r
		WHERE r.room = ?1 AND r.id IN (SELECT record FROM file_sets WHERE room = ?1 AND manifest = ?2
		UNION SELECT record FROM file_items WHERE room = ?1 AND sha256 = ?2) ORDER BY 1`, room, sha, string(core.KindReplace))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ShownVersion reports whether a read showed agent version of message msg
// in room: a receipt or text mark at that version, or a confirmation of
// it.
func (rd *Reader) ShownVersion(agent, room, msg, version string) (bool, error) {
	var n int
	err := rd.tx.QueryRow(`SELECT (SELECT count(*) FROM shown WHERE agent = ?1 AND room = ?2 AND msg = ?3 AND version = ?4)
		+ (SELECT count(*) FROM reads WHERE agent = ?1 AND room = ?2 AND msg = ?3 AND version = ?4)`,
		agent, room, msg, version).Scan(&n)
	return n > 0, err
}
