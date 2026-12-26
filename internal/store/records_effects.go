package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

func reasonFor(rd *Reader, id, author string, f core.RecordFields, o PutOpts, hasBody bool) (string, error) {
	target := ""
	switch f.Kind {
	case core.KindMessage:
		target = id
	case core.KindReplace:
		target = f.Ref
	}
	if target != "" {
		var n int
		if err := rd.tx.QueryRow(sqlWithdrawsOf, f.Room, target, author).Scan(&n); err != nil {
			return "", err
		}
		if n > 0 {
			return ReasonWithdrawn, nil
		}
	}
	if o.Steady.IsZero() {
		o.Steady = o.Now
	}
	switch {
	case !o.MayRead:
		return ReasonNotAdmitted, nil
	case o.Undecided:
		return ReasonMissing, nil
	case TextExpired(f.Created, o.Steady):
		return ReasonExpired, nil
	case hasBody || (f.Kind != core.KindMessage && f.Kind != core.KindReplace):
		return ReasonLive, nil
	}
	return ReasonMissing, nil
}

func effectOf(rd *Reader, author string, f core.RecordFields) (string, error) {
	target := f.Ref
	if f.Kind == core.KindMessage {
		target = f.Parent
	}
	if target == "" {
		return EffectOK, nil
	}
	t, ok, err := rd.Record(f.Room, target)
	if err != nil || !ok {
		return EffectUnresolved, err
	}
	tf := t.Record.Fields()
	good := tf.Kind == core.KindMessage
	switch f.Kind {
	case core.KindMessage:
		want := tf.Thread
		if want == "" {
			want = t.Record.ID()
		}
		good = good && f.Thread == want
	case core.KindWithdraw, core.KindReplace:
		good = good && t.Record.Author() == author
	case core.KindHandled:
		good = good && CanHandle(tf, t.Record.Author(), author, f.Agent)
	}
	if good {
		return EffectOK, nil
	}
	return EffectBadReference, nil
}

func CanHandle(f core.RecordFields, author, node, agent string) bool {
	if f.Kind != core.KindMessage {
		return false
	}
	if len(f.To) == 0 {
		return f.AskHandled && !(author == node && f.Agent == agent)
	}
	for _, a := range f.To {
		if a.Node == node && a.Agent == agent {
			return true
		}
	}
	return false
}

const (
	whereDependantsByRef    = `WHERE room = ? AND ref = ? AND effect = ?`
	whereDependantsByParent = `WHERE room = ? AND parent = ? AND effect = ? AND ref != ?`
	sqlWithdrawsOf          = `SELECT count(*) FROM records WHERE room = ? AND ref = ? AND author = ? AND +kind = 'withdraw'`
	whereByRef              = `WHERE room = ? AND ref = ?`
	whereByThread           = `WHERE room = ? AND thread = ? AND +kind = 'message'`
	whereThreadRoot         = `WHERE room = ? AND id = ? AND +kind = 'message' AND thread != ?`

	sqlWithdrawMessage = `UPDATE records SET body = NULL, reason = ? WHERE room = ? AND id = ? AND author = ? AND +kind = 'message'
		` + returningNoted
	sqlWithdrawReplaces = `UPDATE records SET body = NULL, reason = ? WHERE room = ? AND ref = ? AND author = ? AND +kind = 'replace'
		AND NOT EXISTS (SELECT 1 FROM records t WHERE t.room = ? AND t.id = ? AND t.kind != 'message') ` + returningNoted
)

func resolveDependants(tx *sql.Tx, rd *Reader, room, id string) error {
	deps, err := dependants(rd, room, id)
	if err != nil {
		return err
	}
	if len(deps) != 0 {

		stateOf(tx).inboxLabel = ""
	}
	for _, d := range deps {
		e, err := effectOf(rd, d.Record.Author(), d.Record.Fields())
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE records SET effect = ? WHERE room = ? AND id = ?`,
			e, room, d.Record.ID()); err != nil {
			return err
		}
	}
	return nil
}

func dependants(rd *Reader, room, id string) ([]Held, error) {
	deps, err := rd.query(whereDependantsByRef, room, id, EffectUnresolved)
	if err != nil {
		return nil, err
	}
	byParent, err := rd.query(whereDependantsByParent, room, id, EffectUnresolved, id)
	return append(deps, byParent...), err
}

func idAt(tx *sql.Tx, room, author, epoch string, seq int64) (string, error) {
	var id string
	err := tx.QueryRow(`SELECT id FROM records WHERE room = ? AND author = ? AND epoch = ? AND seq = ?`,
		room, author, epoch, seq).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

const (
	expiryCandidates = `reason IN ('live', 'missing')`
	sqlExpireLive    = `UPDATE records SET body = NULL, reason = ? WHERE ` + expiryCandidates +
		` AND reason = 'live' AND created <= ? ` + returningNoted
	sqlMissingPairs = `SELECT DISTINCT +room, author FROM records WHERE ` + expiryCandidates +
		` AND reason = 'missing' AND created <= ?`
)

func (s *Store) ExpireText(ctx context.Context, now time.Time, undecided func(*Reader) (map[[2]string]bool, error)) (int64, error) {
	var n int64
	cutoff := ms(now.Add(-Retention))
	var due bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM client_refs WHERE at <= ?1)
		OR EXISTS (SELECT 1 FROM requests WHERE kind = ?2 AND state != ?3 AND decided_at <= ?1)
		OR EXISTS (SELECT 1 FROM records WHERE `+expiryCandidates+` AND created <= ?1)
		OR EXISTS (SELECT 1 FROM sessions WHERE used_at <= ?4)`,
		cutoff, RequestSendFiles, RequestPending, ms(now.Add(-SessionRetention))).Scan(&due); err != nil || !due {
		return 0, err
	}
	err := s.tx(ctx, func(tx *sql.Tx) (err error) {
		// Text kept for an undecided room stays past retention: no row changes then.
		var before int64
		if err := tx.QueryRow(`SELECT total_changes()`).Scan(&before); err != nil {
			return err
		}
		defer func() {
			var after int64
			if err == nil {
				err = tx.QueryRow(`SELECT total_changes()`).Scan(&after)
				stateOf(tx).nothing = after == before
			}
			for _, n := range stateOf(tx).notes {
				readingChanged(tx, textsEnded, n.room)
			}
		}()
		if err := pruneClientRefs(tx, now); err != nil {
			return err
		}
		if err := pruneSends(tx, now); err != nil {
			return err
		}
		if err := pruneSessions(tx, now); err != nil {
			return err
		}
		var keep map[[2]string]bool
		if undecided != nil {
			var err error
			if keep, err = undecided(&Reader{tx: tx}); err != nil {
				return err
			}
		}
		const q = `UPDATE records SET body = NULL, reason = ? WHERE ` + expiryCandidates + ` AND created <= ? ` + returningNoted
		if len(keep) == 0 {
			c, err := queryNoted(tx, q, ReasonExpired, cutoff)
			n = c
			return err
		}

		if n, err = queryNoted(tx, sqlExpireLive, ReasonExpired, cutoff); err != nil {
			return err
		}
		rows, err := tx.Query(sqlMissingPairs, cutoff)
		if err != nil {
			return err
		}
		var pairs [][2]string
		for rows.Next() {
			var k [2]string
			if err := rows.Scan(&k[0], &k[1]); err != nil {
				rows.Close()
				return err
			}
			if !keep[k] {
				pairs = append(pairs, k)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, k := range pairs {
			c, err := queryNoted(tx, `UPDATE records SET body = NULL, reason = ? WHERE reason = 'missing' AND created <= ?
				AND room = ? AND author = ? `+returningNoted, ReasonExpired, cutoff, k[0], k[1])
			if err != nil {
				return err
			}
			n += c
		}
		return nil
	})
	return n, err
}

func (s *Store) NoteKnown(ctx context.Context, room, author, epoch string, known int64, at time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		streamsChanged(tx, room)
		_, err := tx.Exec(`INSERT INTO streams (room, author, epoch, contig, known, known_at) VALUES (?,?,?,0,?,?)
			ON CONFLICT (room, author, epoch) DO UPDATE SET known = excluded.known, known_at = excluded.known_at
			WHERE excluded.known > streams.known`, room, author, epoch, known, ms(at))
		return err
	})
}
