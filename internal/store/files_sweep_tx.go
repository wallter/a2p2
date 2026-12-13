package store

// The sweep transaction: what sweepTx drops in one transaction, and
// the reads it needs.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

type fkey struct{ msg, sha string }

func sweepTx(tx *sql.Tx, room, self string, now time.Time, aside bool) (int, error) {
	dropped := 0
	msgs := map[string]*MessageFiles{}
	info := func(msg string) (*MessageFiles, error) {
		if mf := msgs[msg]; mf != nil {
			return mf, nil
		}
		mf, err := messageFiles(tx, room, msg, self, now, aside)
		if err == nil {
			msgs[msg] = mf
		}
		return mf, err
	}
	keys := func(q string) ([]fkey, error) {
		rows, err := tx.Query(q, room)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []fkey
		for rows.Next() {
			var k fkey
			if err := rows.Scan(&k.msg, &k.sha); err != nil {
				return nil, err
			}
			out = append(out, k)
		}
		return out, rows.Err()
	}
	heldAny := func(k fkey) (bool, error) { return (&Reader{tx: tx}).HeldForAny(room, k.msg, k.sha) }
	referenced := func(k fkey) (bool, error) {
		mf, err := info(k.msg)
		if err != nil {
			return false, err
		}
		any, err := heldAny(k)
		if err != nil {
			return false, err
		}
		return mf.Referenced(k.sha, any), nil
	}
	exec := func(q string, args ...any) error {
		res, err := tx.Exec(q, args...)
		if err == nil {
			if c, _ := res.RowsAffected(); c > 0 {
				dropped += int(c)
			}
		}
		return err
	}

	// Decide everything first, from the rows as they are, then drop.
	type drop struct {
		kind string
		k    fkey
	}
	var drops []drop
	for _, t := range []struct{ kind, q string }{
		{"for", `SELECT msg, sha256 FROM file_for WHERE room = ?`},
		{"part", `SELECT msg, sha256 FROM file_parts WHERE room = ?`},
		{"copy", `SELECT DISTINCT msg, sha256 FROM file_copies WHERE room = ?`},
		{"obs", `SELECT DISTINCT msg, sha256 FROM file_obs WHERE room = ?`},
	} {
		ks, err := keys(t.q)
		if err != nil {
			return 0, err
		}
		for _, k := range ks {
			ok, err := referenced(k)
			if err != nil {
				return 0, err
			}
			if !ok {
				drops = append(drops, drop{t.kind, k})
			}
		}
	}
	touched := map[string]bool{}
	for _, d := range drops {
		switch d.kind {
		case "for":
			if err := exec(`DELETE FROM file_for WHERE room = ? AND msg = ? AND sha256 = ?`, room, d.k.msg, d.k.sha); err != nil {
				return 0, err
			}
			touched[d.k.sha] = true
		case "part":
			size := partSize(tx, room, d.k.msg, d.k.sha)
			if err := exec(`DELETE FROM file_parts WHERE room = ? AND msg = ? AND sha256 = ?`, room, d.k.msg, d.k.sha); err != nil {
				return 0, err
			}
			if err := trash(tx, partRel(room, d.k.msg, d.k.sha), "part", room, d.k.msg, d.k.sha, size, "", now); err != nil {
				return 0, err
			}
		case "copy":
			rows, err := tx.Query(`SELECT path, size, ident FROM file_copies WHERE room = ? AND msg = ? AND sha256 = ?`, room, d.k.msg, d.k.sha)
			if err != nil {
				return 0, err
			}
			type cp struct {
				path, ident string
				size        int64
			}
			var cps []cp
			for rows.Next() {
				var c cp
				if err := rows.Scan(&c.path, &c.size, &c.ident); err != nil {
					rows.Close()
					return 0, err
				}
				cps = append(cps, c)
			}
			rows.Close()
			for _, c := range cps {
				if err := trash(tx, c.path, "copy", room, d.k.msg, d.k.sha, c.size, c.ident, now); err != nil {
					return 0, err
				}
			}
			if err := exec(`DELETE FROM file_copies WHERE room = ? AND msg = ? AND sha256 = ?`, room, d.k.msg, d.k.sha); err != nil {
				return 0, err
			}
		case "obs":
			if err := exec(`DELETE FROM file_obs WHERE room = ? AND msg = ? AND sha256 = ?`, room, d.k.msg, d.k.sha); err != nil {
				return 0, err
			}
		}
	}
	for sha := range touched {
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM file_for WHERE room = ? AND sha256 = ?`, room, sha).Scan(&n); err != nil {
			return 0, err
		}
		if n == 0 {
			// queued with its size: its bytes count against the budgets
			// until its file is removed (usageSQL)
			var size int64
			if err := tx.QueryRow(`SELECT size FROM files WHERE room = ? AND sha256 = ?`, room, sha).Scan(&size); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return 0, err
			}
			if err := exec(`DELETE FROM files WHERE room = ? AND sha256 = ?`, room, sha); err != nil {
				return 0, err
			}
			if err := trash(tx, blobRel(room, sha), "blob", room, "", sha, size, "", now); err != nil {
				return 0, err
			}
		}
	}

	// Wants and carry jobs: for the winning version they were issued for,
	// lapsing after WantLife; a lapsed one is "gave up" for GaveUpLife.
	ws, err := (&Reader{tx: tx}).allWants(room)
	if err != nil {
		return 0, err
	}
	if aside {
		ws = nil // nothing is fetched for a room set aside
	}
	for _, w := range ws {
		mf, err := info(w.Msg)
		if err != nil {
			return 0, err
		}
		_, _, listed := mf.Listed(w.SHA384)
		switch {
		case !listed || mf.Winner.ID != w.Version:
			// An edit: the want goes, and so does what an upload against it
			// left, or the part would hold its size with no want left to
			// count it or finish it (F10).
			err = exec(`DELETE FROM file_wants WHERE room = ? AND msg = ? AND sha256 = ?`, room, w.Msg, w.SHA384)
			if err == nil {
				err = dropPartFrom(tx, room, w.Msg, w.SHA384, w.Lapsed, now)
			}
		case !w.Lapsed.IsZero() && !now.Before(w.Lapsed.Add(core.GaveUpLife)),
			w.List && (!w.Lapsed.IsZero() || !now.Before(w.At.Add(core.WantLife)) || w.Tries >= core.WantTries):
			// one for a missing list goes at once: the list's next retry
			// makes a new one
			err = exec(`DELETE FROM file_wants WHERE room = ? AND msg = ? AND sha256 = ?`, room, w.Msg, w.SHA384)
			if err == nil {
				err = dropPartFrom(tx, room, w.Msg, w.SHA384, w.Lapsed, now)
			}
		case w.Lapsed.IsZero() && (!now.Before(w.At.Add(core.WantLife)) || w.Tries >= core.WantTries):
			err = exec(`UPDATE file_wants SET lapsed_at = ? WHERE room = ? AND msg = ? AND sha256 = ?`, ms(now), room, w.Msg, w.SHA384)
			if err == nil {
				err = dropLapsedPart(tx, room, w.Msg, w.SHA384, now)
			}
		case !w.Lapsed.IsZero():
			// lapsed, with a part an upload left still there (F10)
			err = dropPartFrom(tx, room, w.Msg, w.SHA384, w.Lapsed, now)
		}
		if err != nil {
			return 0, err
		}
	}

	// List states of versions that are no longer the one to keep.
	rows, err := tx.Query(`SELECT l.record, l.state, s.manifest FROM file_lists l JOIN file_sets s
		ON s.room = l.room AND s.record = l.record WHERE l.room = ?`, room)
	if err != nil {
		return 0, err
	}
	type lrow struct{ record, state, manifest string }
	var ls []lrow
	for rows.Next() {
		var l lrow
		if err := rows.Scan(&l.record, &l.state, &l.manifest); err != nil {
			rows.Close()
			return 0, err
		}
		ls = append(ls, l)
	}
	rows.Close()
	for _, l := range ls {
		if l.state == ListInvalid {
			continue // for good (F12)
		}
		msg, err := msgOfRecord(tx, room, l.record)
		if err != nil {
			return 0, err
		}
		mf, err := info(msg)
		if err != nil {
			return 0, err
		}
		if mf.Gone || mf.Winner == nil || mf.Winner.ID != l.record || !mf.Winner.Keep {
			if err := exec(`DELETE FROM file_lists WHERE room = ? AND record = ?`, room, l.record); err != nil {
				return 0, err
			}
		}
	}

	// Parsed lists of versions no longer retained (withdrawn, expired,
	// outside this machine's permission, its author voided): their names,
	// sizes and hashes go and the list is no longer verified, so they
	// never seed another record's list (finding 8).
	srows, err := tx.Query(`SELECT record FROM file_sets WHERE room = ? AND ok = 1`, room)
	if err != nil {
		return 0, err
	}
	var okRecs []string
	for srows.Next() {
		var r string
		if err := srows.Scan(&r); err != nil {
			srows.Close()
			return 0, err
		}
		okRecs = append(okRecs, r)
	}
	srows.Close()
	for _, rec := range okRecs {
		msg, err := msgOfRecord(tx, room, rec)
		if err != nil {
			return 0, err
		}
		mf, err := info(msg)
		if err != nil {
			return 0, err
		}
		kept := false
		for _, v := range mf.Versions {
			kept = kept || v.ID == rec && v.Keep
		}
		if mf.Winner != nil && mf.Winner.ID == rec && mf.Winner.Keep {
			kept = true
		}
		if mf.Gone || !kept {
			if err := exec(`DELETE FROM file_items WHERE room = ? AND record = ?`, room, rec); err != nil {
				return 0, err
			}
			if err := exec(`UPDATE file_sets SET ok = 0 WHERE room = ? AND record = ?`, room, rec); err != nil {
				return 0, err
			}
			dropped++
		}
	}

	// Staged sends: expired, voided, or replacing what changed.
	sends, err := pendingSends(tx, room)
	if err != nil {
		return 0, err
	}
	voided := false
	if !aside {
		if voided, err = selfVoided(tx, room, self); err != nil {
			return 0, err
		}
	}
	for _, q := range sends {
		reason := ""
		var d SendDraft
		_ = json.Unmarshal([]byte(q.Draft), &d)
		switch {
		case voided:
			reason = ReasonSendVoided
		case !now.Before(q.Created.Add(core.StagingLife)):
			reason = ReasonSendExpired
		case aside:
		default:
			ok, err := StillReplaceable(&Reader{tx: tx}, room, self, d, now)
			if err != nil {
				return 0, err
			}
			if !ok {
				reason = ReasonSendReplaced
			}
		}
		if reason == "" {
			continue
		}
		state := RequestFailed
		if reason == ReasonSendExpired {
			state = RequestDeclined
		}
		if err := exec(`UPDATE requests SET state = ?, reason = ?, decided_at = ?, `+draftDone+` WHERE id = ? AND state = ?`,
			state, reason, ms(now), q.ID, RequestPending); err != nil {
			return 0, err
		}
		stRoom, stSize := stageSize(tx, q.ID)
		if err := trash(tx, stageDirRel(q.ID), "stage", stRoom, q.ID, "", stSize, "", now); err != nil {
			return 0, err
		}
		dropped++ // a decided send: its writer's inbox lists it, and its stage is queued for deletion
	}
	return dropped, nil
}

func (rd *Reader) allWants(room string) ([]FileWant, error) {
	rows, err := rd.tx.Query(`SELECT `+wantCols+` FROM file_wants WHERE room = ?`, room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FileWant
	for rows.Next() {
		w, err := scanWant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// msgOfRecord is the message a version is of: itself, or its ref.
func msgOfRecord(tx *sql.Tx, room, record string) (string, error) {
	var kind, ref string
	err := tx.QueryRow(`SELECT kind, ref FROM records WHERE room = ? AND id = ?`, room, record).Scan(&kind, &ref)
	if errors.Is(err, sql.ErrNoRows) {
		return record, nil
	}
	if kind == string(core.KindReplace) {
		return ref, err
	}
	return record, err
}

func pendingSends(tx *sql.Tx, room string) ([]Request, error) {
	rows, err := tx.Query(`SELECT `+requestCols+` FROM requests WHERE room = ? AND kind = ? AND state = ?`,
		room, RequestSendFiles, RequestPending)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Request
	for rows.Next() {
		q, err := scanRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}
