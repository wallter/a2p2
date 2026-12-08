package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// clientRefsStep is migration 19 (D90), the client_refs table: a
// program's key for one send, so that a send repeated after a lost answer
// writes no second message. A row is written in the same transaction as
// the record it names and removed by the pruning pass once it is
// Retention old.
const clientRefsStep = `
CREATE TABLE client_refs (
	agent  TEXT NOT NULL,
	ref    TEXT NOT NULL,
	digest TEXT NOT NULL,
	room   TEXT NOT NULL,
	record TEXT NOT NULL,
	created INTEGER NOT NULL,
	at     INTEGER NOT NULL,
	PRIMARY KEY (agent, ref)
);
CREATE INDEX client_refs_at ON client_refs(at);
`

// ClientRef is a send's key: Agent's label, the program's Ref and the
// Digest of the request it came with.
type ClientRef struct {
	Agent, Ref, Digest string
}

// ErrClientRefOther is a key already used by the same agent for a
// different request.
var ErrClientRefOther = errors.New("client_ref already used for a different message")

// Prior is the send a repeated key names: its record, room and creation
// time, as the first answer gave them.
type Prior struct {
	ID, Room string
	Created  time.Time
}

// WriteRef is Write for a send with a key, in one transaction: a key
// already held with the same digest returns its Prior and writes nothing;
// with another digest it returns ErrClientRefOther; otherwise the record
// is written and the key stored beside it.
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
			// The first answer only while its room is still held here:
			// a room left since refuses as a new send to it would.
			var x int
			switch err := tx.QueryRow(`SELECT 1 FROM rooms WHERE id = ? AND left_at = 0`, p.Room).Scan(&x); {
			case errors.Is(err, sql.ErrNoRows):
				return ErrNotFound
			case err != nil:
				return err
			}
			p.Created = time.UnixMilli(created)
			prior = &p
			return nil
		case !errors.Is(err, sql.ErrNoRows):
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
		_, err = tx.Exec(`INSERT INTO client_refs (agent, ref, digest, room, record, created, at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			ref.Agent, ref.Ref, ref.Digest, f.Room, r.ID(), ms(f.Created), ms(now))
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return r, prior, nil
}

// pruneClientRefs removes the keys stored Retention or more before now.
func pruneClientRefs(tx *sql.Tx, now time.Time) error {
	_, err := tx.Exec(`DELETE FROM client_refs WHERE at <= ?`, ms(now.Add(-Retention)))
	return err
}
