// Reports of peers written down, and dropped when the peer is no longer a member
// or the report is too old.

package store

import (
	"database/sql"
	"sort"
	"time"
)

// dropObserved deletes the row, or with allOf every row of the peer in the room.
func (t *Tx) dropObserved(k obsKey) error {
	t.state.dates.drop(k)
	_, err := t.read.Exec(`DELETE FROM observed WHERE room = ? AND peer = ? AND (author = ? OR ?)`, k.room, k.peer, k.author, k.author == allOf)
	return err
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
		h.held = at.Valid && f.ok(h.from, t.heardAt(obsKey{room, h.from, h.author}, at.Int64))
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
