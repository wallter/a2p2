package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

type ClientRef struct {
	Agent, Ref, Digest string
}

var ErrClientRefOther = errors.New("client_ref already used for a different message")

type Prior struct {
	ID, Room string
	Created  time.Time
}

func (s *Store) WriteRef(ctx context.Context, now time.Time, ref ClientRef,
	build func(*Reader) (*core.VerifiedRecord, error)) (*core.VerifiedRecord, *Prior, error) {
	var r *core.VerifiedRecord
	var prior *Prior
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var p Prior
		var digest string
		var created int64
		switch err := tx.QueryRow(`SELECT digest, record, room, created FROM client_refs WHERE agent = ? AND ref = ?`,
			ref.Agent, ref.Ref).Scan(&digest, &p.ID, &p.Room, &created); {
		case err == nil:
			if digest != ref.Digest {
				return ErrClientRefOther
			}

			var x int
			switch err := tx.QueryRow(`SELECT 1 FROM rooms WHERE id = ? AND left_at = 0`, p.Room).Scan(&x); {
			case errors.Is(err, sql.ErrNoRows):
				return ErrNotFound
			case err != nil:
				return err
			}
			p.Created = time.UnixMilli(created)
			prior = &p
			stateOf(tx).inboxUnchanged = true
			return nil
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		var err error
		if r, err = build(&Reader{tx: tx}); err != nil {
			return err
		}
		f, err := placeLocal(tx, r, now)
		changesOnly(tx, f.Room)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO client_refs (agent, ref, digest, room, record, created, at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			ref.Agent, ref.Ref, ref.Digest, f.Room, r.ID(), ms(f.Created), ms(now))
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return r, prior, nil
}

func (s *Store) ClientRefRoom(ctx context.Context, agent, ref string) (string, bool, error) {
	var room string
	var found bool
	err := s.View(ctx, func(rd *Reader) error {
		switch err := rd.tx.QueryRow(`SELECT c.room FROM client_refs c JOIN rooms r ON r.id = c.room AND r.left_at = 0 WHERE c.agent = ? AND c.ref = ?`,
			agent, ref).Scan(&room); {
		case err == nil:
			found = true
			return nil
		case errors.Is(err, sql.ErrNoRows):
			return nil
		default:
			return err
		}
	})
	return room, found, err
}

// SentUnder reports whether the agent sent the record under a reference that
// starts with prefix.
func (rd *Reader) SentUnder(agent, prefix, record string) (found bool, err error) {
	err = rd.tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM client_refs WHERE agent = ? AND ref >= ? AND ref < ? AND record = ?)`,
		agent, prefix, prefix+"\x7f", record).Scan(&found)
	return found, err
}

func pruneClientRefs(tx *sql.Tx, now time.Time) error {
	_, err := tx.Exec(`DELETE FROM client_refs WHERE at <= ?`, ms(now.Add(-Retention)))
	return err
}
