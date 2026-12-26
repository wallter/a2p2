// What peers reported to hold, read back: the last contact, and who has a copy of
// a message.

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/wire"
)

type Observation struct {
	Author string
	Digest string
	Detail []wire.StreamDetail
	Log    *PeerLog
	At     time.Time
}

type PeerLog struct {
	Heads []string `json:"heads"`
	Extra []string `json:"extra,omitempty"`
}

type Copy struct {
	Peer string
	At   time.Time
}

func (rd *Reader) Observed(room, peer string) ([]Observation, error) {
	rows, err := rd.tx.Query(`SELECT author, digest, detail, at FROM observed WHERE room = ? AND peer = ?
		ORDER BY author`, room, peer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Observation
	for rows.Next() {
		var o Observation
		var detail sql.NullString
		var at int64
		if err := rows.Scan(&o.Author, &o.Digest, &detail, &at); err != nil {
			return nil, err
		}
		o.At = rd.dates().of(obsKey{room, peer, o.Author}, at)
		if detail.Valid {
			if o.Author == "" {
				o.Log = &PeerLog{}
				if err := json.Unmarshal([]byte(detail.String), o.Log); err != nil {
					return nil, errors.New("stored peer log does not parse")
				}
			} else {
				o.Detail = []wire.StreamDetail{}
				if err := json.Unmarshal([]byte(detail.String), &o.Detail); err != nil {
					return nil, errors.New("stored detail does not parse")
				}
			}
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (rd *Reader) dates() *observedDates { return &stateOf(rd.tx).s.dates }

func (rd *Reader) LastHeard(peers ...string) (map[string]time.Time, error) {
	q, args := `SELECT peer, MAX(at) FROM observed`, make([]any, len(peers))
	if len(peers) > 0 {
		q += ` WHERE peer IN (?` + strings.Repeat(",?", len(peers)-1) + `)`
		for i, p := range peers {
			args[i] = p
		}
	}
	out, err := times(rd.tx.Query(q+` GROUP BY peer`, args...))
	if err == nil {
		rd.dates().newest(out, func(k obsKey) (string, bool) { return k.peer, len(peers) == 0 || slices.Contains(peers, k.peer) })
	}
	return out, err
}

// RoomContact is when another machine was last in contact about each room, or
// about the one given.
func (rd *Reader) RoomContact(room ...string) (map[string]time.Time, error) {
	q, args := `SELECT room, MAX(at) FROM observed`, []any{}
	if len(room) > 0 {
		q, args = q+` WHERE room = ?`, append(args, room[0])
	}
	out, err := times(rd.tx.Query(q+` GROUP BY 1`, args...))
	if err == nil {
		rd.dates().newest(out, func(k obsKey) (string, bool) { return k.room, len(room) == 0 || k.room == room[0] })
	}
	return out, err
}

func times(rows *sql.Rows, err error) (map[string]time.Time, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var key string
		var at int64
		if err := rows.Scan(&key, &at); err != nil {
			return nil, err
		}
		out[key] = fromMS(at)
	}
	return out, rows.Err()
}

func (rd *Reader) Copies(room, author, epoch string, seq int64) ([]Copy, error) {
	rows, err := rd.tx.Query(`SELECT peer, detail, at FROM observed WHERE room = ? AND author = ?
		AND detail IS NOT NULL ORDER BY peer`, room, author)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Copy
	for rows.Next() {
		var peer, detail string
		var at int64
		if err := rows.Scan(&peer, &detail, &at); err != nil {
			return nil, err
		}
		var d []wire.StreamDetail
		if err := json.Unmarshal([]byte(detail), &d); err != nil {
			return nil, errors.New("stored detail does not parse")
		}
		if HoldsText(d, epoch, seq) {
			out = append(out, Copy{Peer: peer, At: rd.dates().of(obsKey{room, peer, author}, at)})
		}
	}
	return out, rows.Err()
}

func HoldsText(detail []wire.StreamDetail, epoch string, seq int64) bool {
	for _, s := range detail {
		if s.E != epoch {
			continue
		}
		if seq <= s.X || seq > s.C {
			return false
		}
		i := sort.Search(len(s.NB), func(i int) bool { return s.NB[i] >= seq })
		return i == len(s.NB) || s.NB[i] != seq
	}
	return false
}
