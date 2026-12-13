package store

// The Reader's file questions: what bytes and files a message holds here,
// its wants and its copies.

import (
	"database/sql"
	"errors"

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
