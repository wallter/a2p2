package store

// file_wants: wants and carry jobs for downloads, chosen for an agent
// and lapsed or not.

import (
	"context"
	"database/sql"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// IssueWant records a want or a carry job, reserving its size, unless one
// lives or lapsed for the same file of the message. It reports whether
// one was issued; ErrNoSpace if its size does not fit.
func (s *Store) IssueWant(ctx context.Context, w FileWant) (bool, error) {
	if !checkIDs(w.Room, w.Msg, w.SHA384) || !validMsgID(w.Version) || !core.ValidNode(w.Author) {
		return false, ErrBadPath
	}
	issued := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM file_wants WHERE room = ? AND msg = ? AND sha256 = ?`,
			w.Room, w.Msg, w.SHA384).Scan(&n); err != nil || n > 0 {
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
			// each live want by its whole size, as the room's usage counts
			// it (a part at its declared size): bytes received are checked
			// only once the file is whole, so they free nothing before it
			// is held and its want goes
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

// DropWant removes a want, lapsed or not.
func (s *Store) DropWant(ctx context.Context, room, msg, sha string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM file_wants WHERE room = ? AND msg = ? AND sha256 = ?`, room, msg, sha)
		return err
	})
}

// dropLapsedPart drops the part of a want that has just lapsed, in the
// same transaction: an upload takes a chunk only against a live want and
// a fetch starts from zero, so nothing can finish that part, and it would
// hold its full size of the room budget for as long as the message lists
// the file (F10).
func dropLapsedPart(tx *sql.Tx, room, msg, sha string, now time.Time) error {
	return dropPartFrom(tx, room, msg, sha, time.Time{}, now)
}

// dropPartFrom is dropLapsedPart for a part reserved no later than
// before (zero: any). A want that lapsed at before took no upload after
// it, so a part reserved later is an agent's fetch in progress and stays;
// one reserved earlier is what an upload left.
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

// WantsToSend chooses, in one transaction, the wants for author's
// messages to put in the answer to its pull (PROTOCOL 10.4): at most max,
// manifests first, each at most once per repeat. A want already sent and
// still here counts a try; one with WantTries tries lapses instead of
// going out. ok, if set, filters the candidates (the node's check that the
// want is still for the winning version), at the time read inside the
// transaction from clock, which every decision here uses [W4].
func (s *Store) WantsToSend(ctx context.Context, room, author string, clock func() time.Time, max int, repeat time.Duration,
	ok func(*Reader, FileWant, time.Time) (bool, error)) ([]FileWant, error) {
	var out []FileWant
	err := s.tx(ctx, func(tx *sql.Tx) error {
		now := clock()
		rd := &Reader{tx: tx}
		due, err := rd.wantsDue(room, author, now, repeat, ok, -1)
		if err != nil {
			return err
		}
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

// WantsDue reports whether WantsToSend would choose a want for author's
// pull now, without recording anything: a held pull of the author ends
// when one is due, so the want reaches it at once (PROTOCOL 10.4).
func (rd *Reader) WantsDue(room, author string, now time.Time, repeat time.Duration,
	ok func(*Reader, FileWant, time.Time) (bool, error)) (bool, error) {
	due, err := rd.wantsDue(room, author, now, repeat, ok, 1)
	return len(due) > 0, err
}

// wantsDue is the choice of WantsToSend: author's wants in room that are
// not lapsed, not sent within repeat and pass ok, manifests first, at most
// max (-1: all).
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
