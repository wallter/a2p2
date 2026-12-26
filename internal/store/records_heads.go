package store

import (
	"database/sql"
	"maps"
	"time"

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

// FirstAfter is, by stream, the first position of the author that is dated
// after that time.
func (r *Reader) FirstAfter(room, author string, after time.Time) (map[string]int64, error) {
	rows, err := r.tx.Query(`SELECT epoch, min(seq) FROM records WHERE room = ? AND kind IN ('message','handled','withdraw','replace')
		AND created > ? AND author = ? GROUP BY epoch`, room, ms(after), author)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var epoch string
		var seq int64
		if err := rows.Scan(&epoch, &seq); err != nil {
			return nil, err
		}
		out[epoch] = seq
	}
	return out, rows.Err()
}
