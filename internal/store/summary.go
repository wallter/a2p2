// Which records of each stream of a room are held here, and which of them have no
// text: what a pull tells the other computer.

package store

import (
	"slices"
	"sort"
	"time"
)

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

func (rd *Reader) Summary(room string, now time.Time) ([]StreamHeld, error) {
	ts := stateOf(rd.tx)
	if ts == nil {
		return rd.summaryScan(room, now)
	}
	if ts.s.summaryHook != nil {
		ts.s.summaryHook("summary:begin")
	}
	out, idx, err := rd.heldStreams(room)
	if err != nil {
		return nil, err
	}
	rt, err := rd.roomTextFor(ts, room)
	if err != nil {
		return nil, err
	}
	if rt == nil {
		return rd.summaryScan(room, now)
	}

	old := map[[2]string][]int64{}
	rows, err := rd.tx.Query(sqlLiveExpired, ms(now.Add(-Retention)), room)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a, e, reason string
		var seq int64
		if err := rows.Scan(&a, &e, &seq, &reason); err != nil {
			rows.Close()
			return nil, err
		}
		if reason == ReasonLive {
			old[[2]string{a, e}] = append(old[[2]string{a, e}], seq)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if ts.s.summaryHook != nil {
		ts.s.summaryHook("summary:expiry")
	}
	for k, i := range idx {
		s := &out[i]
		st, extra := rt[k], old[k]
		if st == nil && len(extra) == 0 {
			continue
		}
		slices.Sort(extra)
		s.PastRetention = len(extra) > 0
		var runs []span
		var missing []missingText
		if st != nil {
			runs, missing = st.runs, st.missing
		}

		if n := sort.Search(len(runs), func(j int) bool { return runs[j].lo > s.Contig }); n < len(runs) {
			runs = runs[:n]
		}
		if len(runs) > 0 && runs[0].lo == 1 {
			s.Floor = min(runs[0].hi, s.Contig)
			runs = runs[1:]
		}
		s.NoBody = expandMerged(runs, extra, s.Contig)
		for _, m := range missing {
			if m.seq <= s.Contig && !TextExpired(fromMS(m.created), now) {
				s.Missing = append(s.Missing, m.seq)
				s.MissingIDs = append(s.MissingIDs, m.id)
			}
		}
	}
	return out, nil
}

const sqlLiveExpired = `SELECT author, epoch, seq, reason FROM records WHERE reason IN ('live', 'missing') AND created <= ?
	AND +room = ?`

func (rd *Reader) heldStreams(room string) ([]StreamHeld, map[[2]string]int, error) {
	rows, err := rd.tx.Query(`SELECT author, epoch, contig FROM streams WHERE room = ? AND contig > 0
		ORDER BY author, epoch`, room)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var out []StreamHeld
	idx := map[[2]string]int{}
	for rows.Next() {
		var s StreamHeld
		if err := rows.Scan(&s.Author, &s.Epoch, &s.Contig); err != nil {
			return nil, nil, err
		}
		idx[[2]string{s.Author, s.Epoch}] = len(out)
		out = append(out, s)
	}
	return out, idx, rows.Err()
}

func (rd *Reader) summaryScan(room string, now time.Time) ([]StreamHeld, error) {
	out, idx, err := rd.heldStreams(room)
	if err != nil {
		return nil, err
	}
	rows, err := rd.tx.Query(`SELECT author, epoch, seq, id, reason, created FROM records WHERE room = ?
		AND (reason != 'live' OR created <= ?) ORDER BY author, epoch, seq`, room, ms(now.Add(-Retention)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a, e, id, reason string
		var seq, created int64
		if err := rows.Scan(&a, &e, &seq, &id, &reason, &created); err != nil {
			return nil, err
		}
		i, ok := idx[[2]string{a, e}]
		if !ok {
			continue
		}
		s := &out[i]
		s.NoBody = append(s.NoBody, seq)
		if reason == ReasonLive {
			s.PastRetention = true
		}
		if reason == ReasonMissing && !TextExpired(fromMS(created), now) {
			s.Missing = append(s.Missing, seq)
			s.MissingIDs = append(s.MissingIDs, id)
		}
	}
	return out, rows.Err()
}
