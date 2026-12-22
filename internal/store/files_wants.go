package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

func (s *Store) IssueWant(ctx context.Context, w FileWant) (bool, error) {
	if !checkIDs(w.Room, w.Msg, w.SHA384) || !validMsgID(w.Version) || !core.ValidNode(w.Author) {
		return false, ErrBadPath
	}
	const wanted = `SELECT count(*) FROM file_wants WHERE room = ? AND msg = ? AND sha256 = ?`
	var had int
	if err := s.db.QueryRowContext(ctx, wanted, w.Room, w.Msg, w.SHA384).Scan(&had); err != nil || had > 0 {
		return false, err
	}
	issued := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow(wanted, w.Room, w.Msg, w.SHA384).Scan(&n); err != nil || n > 0 {
			return err
		}
		if w.Size > 0 {
			why, err := s.fits(tx, w.Room, w.Size)
			if err != nil {
				return err
			}
			if why != nil {
				return why
			}
		}
		if w.Size > 0 && w.Capped {
			var held int64

			if err := tx.QueryRow(`SELECT coalesce(sum(w.size), 0)
				FROM file_wants w WHERE w.room = ? AND w.author = ? AND w.lapsed_at = 0`,
				w.Room, w.Author).Scan(&held); err != nil {
				return err
			}
			if br, _ := s.budgets(); held+w.Size > br/core.AuthorWantShare {
				return ErrNoSpace
			}
		}
		_, err := tx.Exec(`INSERT INTO file_wants (room, msg, version, sha256, author, size, list, at) VALUES (?,?,?,?,?,?,?,?)`,
			w.Room, w.Msg, w.Version, w.SHA384, w.Author, w.Size, w.List, ms(w.At))
		issued = err == nil
		return err
	})
	return issued, err
}

func (s *Store) DropWant(ctx context.Context, room, msg, sha string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM file_wants WHERE room = ? AND msg = ? AND sha256 = ?`, room, msg, sha)
		return err
	})
}

func dropLapsedPart(tx *sql.Tx, room, msg, sha string, now time.Time) error {
	return dropPartFrom(tx, room, msg, sha, time.Time{}, now)
}

func dropPartFrom(tx *sql.Tx, room, msg, sha string, before, now time.Time) error {
	q, args := `DELETE FROM file_parts WHERE room = ? AND msg = ? AND sha256 = ?`, []any{room, msg, sha}
	if !before.IsZero() {
		q, args = q+` AND at <= ?`, append(args, ms(before))
	}
	size := partSize(tx, room, msg, sha)
	res, err := tx.Exec(q, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return trash(tx, partRel(room, msg, sha), "part", room, msg, sha, size, "", now)
	}
	return nil
}

// dropStalePart is dropPartFrom for a sweep: a dry one only looks.
func dropStalePart(tx *sql.Tx, room, msg, sha string, before, now time.Time, dry bool) error {
	if !dry {
		return dropPartFrom(tx, room, msg, sha, before, now)
	}
	var parts int
	err := tx.QueryRow(`SELECT count(*) FROM file_parts WHERE room = ? AND msg = ? AND sha256 = ? AND at <= ?`,
		room, msg, sha, ms(before)).Scan(&parts)
	if err == nil && parts > 0 {
		return errSweepDue
	}
	return err
}

func (s *Store) WantsToSend(ctx context.Context, room, author string, clock func() time.Time, max int, repeat time.Duration,
	ok func(*Reader, FileWant, time.Time) (bool, error)) ([]FileWant, error) {
	var out []FileWant
	// Every pull by a machine this one cannot dial asks: look before writing.
	var any bool
	if err := s.View(ctx, func(rd *Reader) (err error) {
		any, err = rd.WantsDue(room, author, clock(), repeat, ok)
		return err
	}); err != nil || !any {
		return nil, err
	}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		now := clock()
		rd := &Reader{tx: tx}
		due, err := rd.wantsDue(room, author, now, repeat, ok, -1)
		if err != nil {
			return err
		}
		// Another pull may have taken them since the look above.
		stateOf(tx).inboxUnchanged = len(due) == 0
		for _, w := range due {
			if len(out) == max {
				break
			}
			tries := w.Tries
			if !w.Sent.IsZero() {
				tries++
			}
			if tries >= core.WantTries {
				if _, err := tx.Exec(`UPDATE file_wants SET tries = ?, lapsed_at = ? WHERE room = ? AND msg = ? AND sha256 = ?`,
					tries, ms(now), room, w.Msg, w.SHA384); err != nil {
					return err
				}
				if err := dropLapsedPart(tx, room, w.Msg, w.SHA384, now); err != nil {
					return err
				}
				continue
			}
			if _, err := tx.Exec(`UPDATE file_wants SET tries = ?, sent_at = ? WHERE room = ? AND msg = ? AND sha256 = ?`,
				tries, ms(now), room, w.Msg, w.SHA384); err != nil {
				return err
			}
			w.Tries, w.Sent = tries, now
			out = append(out, w)
		}
		return nil
	})
	return out, err
}

func (rd *Reader) WantsDue(room, author string, now time.Time, repeat time.Duration,
	ok func(*Reader, FileWant, time.Time) (bool, error)) (bool, error) {
	due, err := rd.wantsDue(room, author, now, repeat, ok, 1)
	return len(due) > 0, err
}

func (rd *Reader) wantsDue(room, author string, now time.Time, repeat time.Duration,
	ok func(*Reader, FileWant, time.Time) (bool, error), max int) ([]FileWant, error) {
	rows, err := rd.tx.Query(`SELECT `+wantCols+` FROM file_wants WHERE room = ? AND author = ? AND lapsed_at = 0
		ORDER BY list DESC, at, msg, sha256`, room, author)
	if err != nil {
		return nil, err
	}
	var all []FileWant
	for rows.Next() {
		w, err := scanWant(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		all = append(all, w)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []FileWant
	for _, w := range all {
		if len(out) == max {
			break
		}
		if !w.Sent.IsZero() && now.Sub(w.Sent) < repeat {
			continue
		}
		if ok != nil {
			good, err := ok(rd, w, now)
			if err != nil {
				return nil, err
			}
			if !good {
				continue
			}
		}
		out = append(out, w)
	}
	return out, nil
}
