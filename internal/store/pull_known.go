// How far each stream goes according to peers, which may be further than the
// records held here.

package store

import (
	"encoding/json"
	"sort"
	"time"

	"github.com/wallter/a2p2/internal/wire"
)

const MaxHintedStreams = 32

func (t *Tx) NoteKnown(room, peer, author string, known map[string]int64, at time.Time) error {
	type row struct {
		contig, known int64
		from          string
	}
	have := map[string]row{}
	rows, err := t.read.Query(`SELECT epoch, contig, known, known_from FROM streams WHERE room = ? AND author = ?`, room, author)
	if err != nil {
		return err
	}
	for rows.Next() {
		var e string
		var r row
		if err := rows.Scan(&e, &r.contig, &r.known, &r.from); err != nil {
			rows.Close()
			return err
		}
		have[e] = r
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	hinted := 0
	var gone []string
	for e, r := range have {
		if r.from != peer {
			continue
		}
		if _, ok := known[e]; !ok {
			gone = append(gone, e)
		} else if r.contig == 0 {
			hinted++
		}
	}
	sort.Strings(gone)
	for _, e := range gone {
		if err := t.lowerKnown(room, peer, author, e, have[e].contig, 0, at, true, anyReport); err != nil {
			return err
		}
	}
	epochs := make([]string, 0, len(known))
	for e := range known {
		epochs = append(epochs, e)
	}
	sort.Strings(epochs)
	for _, epoch := range epochs {
		c := known[epoch]
		r, ok := have[epoch]
		switch {
		case !ok:
			if c <= 0 || hinted >= MaxHintedStreams {
				continue
			}
			if _, err := t.writeStreams(room).Exec(`INSERT INTO streams (room, author, epoch, contig, known, known_at, known_from)
				VALUES (?,?,?,0,?,?,?)`, room, author, epoch, c, ms(at), peer); err != nil {
				return err
			}
			hinted++
			continue
		case c > r.known && r.from != peer && r.contig == 0:

			if hinted >= MaxHintedStreams {
				continue
			}
			hinted++
		case c > r.known, c < r.known && r.from == peer:
		default:
			continue
		}
		if c < r.known {
			if err := t.lowerKnown(room, peer, author, epoch, r.contig, c, at, false, anyReport); err != nil {
				return err
			}
			continue
		}
		if _, err := t.writeStreams(room).Exec(`UPDATE streams SET known = ?, known_at = ?, known_from = ? WHERE room = ? AND author = ? AND epoch = ?`,
			c, ms(at), peer, room, author, epoch); err != nil {
			return err
		}
	}
	return nil
}

func (t *Tx) lowerKnown(room, peer, author, epoch string, contig, c int64, at time.Time, gone bool, elig reportFilter) error {
	k, from, kat, err := t.otherKnown(room, peer, author, epoch, elig)
	if err != nil {
		return err
	}
	if k > c && k > 0 {
		n := 0
		if contig == 0 {
			if err := t.read.QueryRow(`SELECT count(*) FROM streams WHERE room = ? AND author = ? AND known_from = ? AND contig = 0
				AND epoch <> ?`, room, author, from, epoch).Scan(&n); err != nil {
				return err
			}
		}
		if n < MaxHintedStreams {
			_, err := t.writeStreams(room).Exec(`UPDATE streams SET known = ?, known_at = ?, known_from = ? WHERE room = ? AND author = ? AND epoch = ?`,
				k, kat, from, room, author, epoch)
			return err
		}
	}
	if gone || c <= 0 && contig == 0 {
		return t.dropKnown(room, author, epoch, contig)
	}
	_, err = t.writeStreams(room).Exec(`UPDATE streams SET known = ?, known_at = ?, known_from = ? WHERE room = ? AND author = ? AND epoch = ?`,
		c, ms(at), peer, room, author, epoch)
	return err
}

func (t *Tx) otherKnown(room, peer, author, epoch string, elig reportFilter) (known int64, from string, at int64, err error) {
	rows, err := t.read.Query(`SELECT peer, detail, at FROM observed WHERE room = ? AND author = ? AND peer <> ?
		AND detail IS NOT NULL ORDER BY peer`, room, author, peer)
	if err != nil {
		return 0, "", 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var p, detail string
		var when int64
		if err := rows.Scan(&p, &detail, &when); err != nil {
			return 0, "", 0, err
		}
		when = t.heardAt(obsKey{room, p, author}, when)
		var ds []wire.StreamDetail
		if !elig.ok(p, when) || json.Unmarshal([]byte(detail), &ds) != nil {
			continue
		}
		for _, d := range ds {
			if d.E == epoch && (d.C > known || d.C == known && known > 0 && when > at) {
				known, from, at = d.C, p, when
			}
		}
	}
	return known, from, at, rows.Err()
}

func (t *Tx) dropKnown(room, author, epoch string, contig int64) error {
	q := `UPDATE streams SET known = 0, known_from = '' WHERE room = ? AND author = ? AND epoch = ?`
	if contig == 0 {
		q = `DELETE FROM streams WHERE room = ? AND author = ? AND epoch = ? AND contig = 0`
	}
	_, err := t.writeStreams(room).Exec(q, room, author, epoch)
	return err
}

func (t *Tx) dropHints(room, peer string, keep map[string]bool) error {
	rows, err := t.read.Query(`SELECT DISTINCT author FROM streams WHERE room = ? AND known_from = ?`, room, peer)
	if err != nil {
		return err
	}
	var gone []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			rows.Close()
			return err
		}
		if !keep[a] {
			gone = append(gone, a)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, a := range gone {
		if err := t.NoteKnown(room, peer, a, nil, time.Time{}); err != nil {
			return err
		}
	}
	return nil
}
