package store

import (
	"database/sql"
	"maps"

	"github.com/wallter/a2p2/internal/core"
)

const MaxHeadsPerAuthor = 16

func headsGrow(tx *sql.Tx, f core.RecordFields, author string, contig int64) (bool, error) {
	if ts := stateOf(tx); ts != nil && ts.deferHeads {
		return false, nil
	}
	delta := 0
	if f.Seq == 1 {
		delta = 1
		top := map[string]int64{}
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
	} else {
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

func noteLinks(tx *sql.Tx, f core.RecordFields, author string) error {
	for _, l := range f.Links {
		if _, err := tx.Exec(`UPDATE streams SET linked = max(linked, ?) WHERE room = ? AND author = ? AND epoch = ?`,
			l.Seq, f.Room, author, l.Epoch); err != nil {
			return err
		}
	}
	return nil
}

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

func (t *Tx) DeferHeads(on bool) { t.state.deferHeads = on }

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

type Savepoint struct {
	t     *Tx
	notes int
	drop  map[string]bool
}

func (t *Tx) Savepoint() (*Savepoint, error) {
	if _, err := t.read.Exec(`SAVEPOINT exchange_heads`); err != nil {
		return nil, err
	}
	return &Savepoint{t: t, notes: len(t.state.notes), drop: maps.Clone(t.state.drop)}, nil
}

func (sp *Savepoint) Release() error {
	_, err := sp.t.read.Exec(`RELEASE exchange_heads`)
	return err
}

func (sp *Savepoint) Rollback() error {
	if _, err := sp.t.read.Exec(`ROLLBACK TO exchange_heads`); err != nil {
		return err
	}
	sp.t.state.notes = sp.t.state.notes[:sp.notes]
	sp.t.state.drop = sp.drop
	return sp.Release()
}
