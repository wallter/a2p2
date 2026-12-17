package store

// The head bound of placement: one author never holds more than
// MaxHeadsPerAuthor heads in a room, so a grant can always carry them all
// as its reading frontier (PROTOCOL section 3).

import (
	"database/sql"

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
	delta := 0
	if f.Seq == 1 { // a new stream: a head, less each head it links at its end
		delta = 1
		seen := map[string]bool{}
		for _, l := range f.Links {
			if seen[l.Epoch] {
				continue
			}
			seen[l.Epoch] = true
			var c, linked int64
			err := tx.QueryRow(`SELECT contig, linked FROM streams WHERE room = ? AND author = ? AND epoch = ?`,
				f.Room, author, l.Epoch).Scan(&c, &linked)
			if err == nil && l.Seq == c && linked < c {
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
// value for the records already held, read from the links of each first
// record.
const headsStep = `
ALTER TABLE streams ADD COLUMN linked INTEGER NOT NULL DEFAULT 0;
UPDATE streams SET linked = coalesce((
  SELECT max(j.value ->> 'seq')
  FROM records r, json_each(CASE WHEN json_valid(CAST(r.hdr AS TEXT)) THEN CAST(r.hdr AS TEXT) ELSE '{}' END, '$.links') j
  WHERE r.room = streams.room AND r.author = streams.author AND r.seq = 1
    AND j.value ->> 'epoch' = streams.epoch), 0);
`
