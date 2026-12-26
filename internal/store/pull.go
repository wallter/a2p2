package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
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

type StreamHeld struct {
	Author        string
	Epoch         string
	Contig        int64
	Floor         int64
	NoBody        []int64
	PastRetention bool
	Missing       []int64

	MissingIDs []string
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

type Tx struct {
	read  *sql.Tx
	state *txState
}

func (s *Store) Exchange(ctx context.Context, room string, gen int64, fn func(*Tx) error) (int64, error) {
	var ver int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := checkGen(tx, room, gen); err != nil {
			return err
		}
		t := &Tx{read: tx, state: stateOf(tx)}
		t.state.inboxUnchanged = true
		changesOnly(tx, room)
		if err := fn(t); err != nil {
			return err
		}
		ver = s.changes.Load() + 1
		return nil
	})
	return ver, err
}

func (t *Tx) write() *sql.Tx {
	t.state.inboxUnchanged = false
	return t.read
}

func (t *Tx) writeStreams(room string) *sql.Tx {
	tx := t.write()
	streamsChanged(tx, room)
	return tx
}

// dropObserved deletes the row, or with allOf every row of the peer in the room.
func (t *Tx) dropObserved(k obsKey) error {
	t.state.dates.gone = append(t.state.dates.gone, k)
	_, err := t.read.Exec(`DELETE FROM observed WHERE room = ? AND peer = ? AND (author = ? OR ?)`, k.room, k.peer, k.author, k.author == allOf)
	return err
}

func (t *Tx) Reader() *Reader { return &Reader{tx: t.read} }

func (t *Tx) ApplyLog(b LogBatch) (int64, error) {
	t.state.view = nil // members and names count in every room
	return applyLog(t.write(), b)
}

func (t *Tx) PutRecordPlanned(r *core.VerifiedRecord, gen int64, plan func(*Reader) (RecordPlan, error)) (Outcome, error) {
	if r == nil || r.ID() == "" {
		return "", ErrUnverified
	}
	return putPlanned(t.write(), r, gen, plan)
}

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

type reportFilter struct {
	member map[string]bool
	since  int64
}

var anyReport = reportFilter{}

func (f reportFilter) ok(peer string, at int64) bool {
	return (f.member == nil || f.member[peer]) && at >= f.since
}

func (t *Tx) DropReports(room string, members []string, before time.Time) error {
	f := reportFilter{member: map[string]bool{}, since: ms(before)}
	for _, m := range members {
		f.member[m] = true
	}
	rows, err := t.read.Query(`SELECT DISTINCT peer FROM observed WHERE room = ?`, room)
	if err != nil {
		return err
	}
	var peers []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			rows.Close()
			return err
		}
		peers = append(peers, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	sort.Strings(peers)
	for _, p := range peers {
		if !f.member[p] {
			if err := t.dropObserved(obsKey{room, p, allOf}); err != nil {
				return err
			}
		}
	}
	type hint struct {
		author, epoch, from string
		contig              int64
		held                bool
	}
	rows, err = t.read.Query(`SELECT s.author, s.epoch, s.known_from, s.contig, o.at FROM streams s
		LEFT JOIN observed o ON o.room = s.room AND o.peer = s.known_from AND o.author = s.author AND o.detail IS NOT NULL
		WHERE s.room = ? AND s.known_from <> '' ORDER BY s.author, s.epoch`, room)
	if err != nil {
		return err
	}
	var hs []hint
	for rows.Next() {
		var h hint
		var at sql.NullInt64
		if err := rows.Scan(&h.author, &h.epoch, &h.from, &h.contig, &at); err != nil {
			rows.Close()
			return err
		}
		h.held = at.Valid && f.ok(h.from, at.Int64)
		hs = append(hs, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, h := range hs {
		if h.held {
			continue
		}
		if err := t.lowerKnown(room, h.from, h.author, h.epoch, h.contig, 0, time.Time{}, true, f); err != nil {
			return err
		}
	}
	return nil
}

func (t *Tx) Observe(room, peer string, at time.Time, obs []Observation) error {
	return t.observe(room, peer, at, obs, true)
}

func (t *Tx) ObservePart(room, peer string, at time.Time, obs []Observation) error {
	return t.observe(room, peer, at, obs, false)
}

func (t *Tx) ObserveLog(room, peer string, at time.Time, log PeerLog) error {
	if err := t.putObserved(obsKey{room, peer, ""}, "", jsonText(log), at); err != nil {
		return err
	}
	return t.writeDates(at)
}

func (t *Tx) ForgetLog(room, peer string) error {
	return t.dropObserved(obsKey{room, peer, ""})
}

func (t *Tx) observe(room, peer string, at time.Time, obs []Observation, whole bool) error {
	keep := map[string]bool{}
	for _, o := range obs {
		keep[o.Author] = true
		var detail any
		switch {
		case o.Log != nil:
			detail = jsonText(o.Log)
		case o.Detail != nil:
			detail = jsonText(o.Detail)
		}
		if err := t.putObserved(obsKey{room, peer, o.Author}, o.Digest, detail, at); err != nil {
			return err
		}
	}
	if err := t.writeDates(at); err != nil {
		return err
	}
	if !whole {
		return nil
	}
	rows, err := t.read.Query(`SELECT author FROM observed WHERE room = ? AND peer = ?`, room, peer)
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
		if !keep[a] && a != "" {
			gone = append(gone, a)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, a := range gone {
		if err := t.dropObserved(obsKey{room, peer, a}); err != nil {
			return err
		}
	}
	return t.dropHints(room, peer, keep)
}

func (rd *Reader) ConfirmedJoins(from, to time.Time, actions ...string) (map[string]time.Time, error) {
	out := map[string]time.Time{}
	if len(actions) == 0 {
		return out, nil
	}
	args := []any{RequestApproved, ms(from), ms(to)}
	for _, a := range actions {
		args = append(args, a)
	}
	rows, err := rd.tx.Query(`SELECT node, MAX(decided_at) FROM requests
		WHERE state = ? AND decided_at BETWEEN ? AND ? AND action IN (?`+strings.Repeat(",?", len(actions)-1)+`)
		GROUP BY node`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		var at int64
		if err := rows.Scan(&n, &at); err != nil {
			return nil, err
		}
		out[n] = fromMS(at)
	}
	return out, rows.Err()
}
