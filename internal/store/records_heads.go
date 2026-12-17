package store

// The head bound of placement: one author never holds more than
// MaxHeadsPerAuthor heads in a room, so a grant can always carry them all
// as its reading frontier (PROTOCOL section 3).

import (
	"database/sql"
	"maps"

	"github.com/wallter/a2p2/internal/core"
)

// MaxHeadsPerAuthor bounds the heads one author's streams may have in a
// room on this machine: streams, with a held record, that no other stream
// of the same author links at its last held position. It equals the most
// heads an admission carries per author (PROTOCOL section 3), so an
// admission can name every one of them. A record that would make a
// seventeenth head is not stored (OutcomeTooManyHeads); a first record
// that links the heads it follows never adds one.
const MaxHeadsPerAuthor = 16

// headsGrow reports whether placing f, the next record of its stream, would
// leave its author with more than MaxHeadsPerAuthor heads. contig is the
// stream's held length before f. It reads the streams table only: linked
// is the highest position of a stream that a first record of the same
// author links, so a stream is a head while linked differs from contig.
func headsGrow(tx *sql.Tx, f core.RecordFields, author string, contig int64) (bool, error) {
	if ts := stateOf(tx); ts != nil && ts.deferHeads {
		return false, nil
	}
	delta := 0
	if f.Seq == 1 { // a new stream: a head, less each head it links at its end
		delta = 1
		top := map[string]int64{} // the highest position linked in each stream
		for _, l := range f.Links {
			top[l.Epoch] = max(top[l.Epoch], l.Seq)
		}
		for epoch, seq := range top {
			var c, linked int64
			err := tx.QueryRow(`SELECT contig, linked FROM streams WHERE room = ? AND author = ? AND epoch = ?`,
				f.Room, author, epoch).Scan(&c, &linked)
			if err == nil && seq == c && linked < c {
				delta--
			} else if err != nil && err != sql.ErrNoRows {
				return false, err
			}
		}
	} else { // a stream that was linked at its end is a head again once it grows
		var linked int64
		if err := tx.QueryRow(`SELECT linked FROM streams WHERE room = ? AND author = ? AND epoch = ?`,
			f.Room, author, f.Epoch).Scan(&linked); err != nil {
			return false, err
		}
		if linked == contig {
			delta = 1
		}
	}
	if delta <= 0 {
		return false, nil
	}
	var heads int
	if err := tx.QueryRow(`SELECT count(*) FROM streams WHERE room = ? AND author = ? AND contig > 0 AND linked <> contig`,
		f.Room, author).Scan(&heads); err != nil {
		return false, err
	}
	return heads+delta > MaxHeadsPerAuthor, nil
}

// noteLinks records, for a stored first record, the positions it links.
func noteLinks(tx *sql.Tx, f core.RecordFields, author string) error {
	for _, l := range f.Links {
		if _, err := tx.Exec(`UPDATE streams SET linked = max(linked, ?) WHERE room = ? AND author = ? AND epoch = ?`,
			l.Seq, f.Room, author, l.Epoch); err != nil {
			return err
		}
	}
	return nil
}

// headsStep is the step from version 25 to 26: streams.linked, with its
// value for the records already held. The links of every first record are
// grouped once by room, author and target epoch (one pass over the
// records), then each stream is updated from its group.
const headsStep = `
ALTER TABLE streams ADD COLUMN linked INTEGER NOT NULL DEFAULT 0;
WITH l AS (
  SELECT r.room AS room, r.author AS author, j.value ->> 'epoch' AS epoch, max(j.value ->> 'seq') AS seq
  FROM records r, json_each(CASE WHEN json_valid(CAST(r.hdr AS TEXT)) THEN CAST(r.hdr AS TEXT) ELSE '{}' END, '$.links') j
  WHERE r.seq = 1
  GROUP BY 1, 2, 3)
UPDATE streams SET linked = l.seq FROM l
  WHERE l.room = streams.room AND l.author = streams.author AND l.epoch = streams.epoch;
`

// DeferHeads sets whether the transaction places records without the head
// bound (MaxHeadsPerAuthor), so that a branch and the merge that links it,
// in one page, are placed together. The caller checks OverHeads before the
// transaction commits and rolls back to a Savepoint when it is true.
func (t *Tx) DeferHeads(on bool) { t.state.deferHeads = on }

// OverHeads reports whether any of authors holds more than
// MaxHeadsPerAuthor heads in room. Only the authors a pass placed records
// of are asked, so an author that was over the bound before (a home from
// before it) does not decide for the others.
func (t *Tx) OverHeads(room string, authors []string) (bool, error) {
	for _, a := range authors {
		var n int
		if err := t.read.QueryRow(`SELECT count(*) FROM streams WHERE room = ? AND author = ? AND contig > 0 AND linked <> contig`,
			room, a).Scan(&n); err != nil {
			return false, err
		}
		if n > MaxHeadsPerAuthor {
			return true, nil
		}
	}
	return false, nil
}

// Savepoint is a point inside the exchange's transaction to go back to.
// Rolling back restores the transaction's text notes and drop list; the
// inbox flags the undone writes set may stay set, which at worst causes
// one extra wake.
type Savepoint struct {
	t     *Tx
	notes int
	drop  map[string]bool
}

// Savepoint marks the transaction's present state.
func (t *Tx) Savepoint() (*Savepoint, error) {
	if _, err := t.read.Exec(`SAVEPOINT exchange_heads`); err != nil {
		return nil, err
	}
	return &Savepoint{t: t, notes: len(t.state.notes), drop: maps.Clone(t.state.drop)}, nil
}

// Release keeps what was written since.
func (sp *Savepoint) Release() error {
	_, err := sp.t.read.Exec(`RELEASE exchange_heads`)
	return err
}

// Rollback undoes what was written since, and the notes of it.
func (sp *Savepoint) Rollback() error {
	if _, err := sp.t.read.Exec(`ROLLBACK TO exchange_heads`); err != nil {
		return err
	}
	sp.t.state.notes = sp.t.state.notes[:sp.notes]
	sp.t.state.drop = sp.drop
	return sp.Release()
}
