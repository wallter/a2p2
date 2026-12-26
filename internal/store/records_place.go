package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

func (s *Store) PutRecord(ctx context.Context, r *core.VerifiedRecord, o PutOpts) (Outcome, error) {
	if r == nil || r.ID() == "" {
		return "", ErrUnverified
	}
	var out Outcome
	err := s.tx(ctx, func(tx *sql.Tx) (err error) {
		changesOnly(tx, r.Fields().Room)
		out, err = place(tx, r, o)
		return err
	})
	if err != nil {
		return "", err
	}
	return out, nil
}

func (s *Store) Write(ctx context.Context, now time.Time, build func(*Reader) (*core.VerifiedRecord, error)) (*core.VerifiedRecord, error) {
	var r *core.VerifiedRecord
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		if r, err = build(&Reader{tx: tx}); err != nil {
			return err
		}
		f, err := placeLocal(tx, r, now)
		changesOnly(tx, f.Room)
		return err
	})
	if err != nil {
		return nil, err
	}
	return r, nil
}

func placeLocal(tx *sql.Tx, r *core.VerifiedRecord, now time.Time) (core.RecordFields, error) {
	if r == nil || r.ID() == "" {
		return core.RecordFields{}, ErrUnverified
	}
	f := r.Fields()
	if f.Kind == core.KindMessage && f.Parent == "" && f.Files == "" && len(f.To) == 1 {
		stateOf(tx).inboxLabel = f.To[0].Agent
	}
	out, err := place(tx, r, PutOpts{Now: now, MayRead: true})
	if err == nil && out != OutcomeStored {
		err = &NotPlaced{out}
	}
	if ts := stateOf(tx); err == nil && ts.seenBy != "" {
		err = ts.seen.apply(tx, ts.seenBy, f.Room, ts.seenAt)
	}
	return f, err
}

func place(tx *sql.Tx, r *core.VerifiedRecord, o PutOpts) (Outcome, error) {
	f := r.Fields()
	rd := &Reader{tx: tx}
	var x int
	switch err := tx.QueryRow(`SELECT 1 FROM rooms WHERE id = ? AND left_at = 0`, f.Room).Scan(&x); {
	case errors.Is(err, sql.ErrNoRows):
		return "", ErrNotFound
	case err != nil:
		return "", err
	}
	if f.Created.After(o.Now.Add(FutureSlack)) {
		return OutcomeFuture, nil
	}
	if h, ok, err := rd.Record(f.Room, r.ID()); err != nil {
		return "", err
	} else if ok {
		return repair(tx, rd, h, r, o)
	}
	var contig int64
	switch err := tx.QueryRow(`SELECT contig FROM streams WHERE room = ? AND author = ? AND epoch = ?`,
		f.Room, r.Author(), f.Epoch).Scan(&contig); {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return "", err
	}
	switch {
	case f.Seq <= contig:
		return OutcomeFork, keepFork(tx, r, f, o.Now)
	case f.Seq != contig+1:
		return OutcomeNotNext, nil
	}
	if f.Seq > 1 {
		id, err := idAt(tx, f.Room, r.Author(), f.Epoch, f.Seq-1)
		if err != nil {
			return "", err
		}
		if id != f.Prev {
			return OutcomeFork, keepFork(tx, r, f, o.Now)
		}
	}
	for _, l := range f.Links {
		id, err := idAt(tx, f.Room, r.Author(), l.Epoch, l.Seq)
		if err != nil {
			return "", err
		}
		if id != l.ID {
			return OutcomeLinkMissing, nil
		}
	}

	grown, err := headsGrow(tx, f, r.Author(), contig)
	if err != nil {
		return "", err
	}
	if grown {
		return OutcomeTooManyHeads, nil
	}

	reason, err := reasonFor(rd, r.ID(), r.Author(), f, o, r.Body() != nil)
	if err != nil {
		return "", err
	}
	effect, err := effectOf(rd, r.Author(), f)
	if err != nil {
		return "", err
	}
	var body []byte
	if reason == ReasonLive {
		body = r.Body()
	}
	if _, err := tx.Exec(`INSERT INTO records (room, id, author, epoch, seq, kind, ref, parent, thread, agent,
		created, hdr, sig, body, reason, effect) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		f.Room, r.ID(), r.Author(), f.Epoch, f.Seq, string(f.Kind), f.Ref, f.Parent, f.Thread, f.Agent,
		ms(f.Created), r.Header(), r.Sig(), body, reason, effect); err != nil {
		return "", err
	}
	if reason != ReasonLive {
		noteText(tx, textNote{f.Room, r.Author(), f.Epoch, r.ID(), reason, f.Seq, ms(f.Created)})
	}
	if err := hook(tx, "put:inserted"); err != nil {
		return "", err
	}
	if f.Files != "" && (f.Kind == core.KindMessage || f.Kind == core.KindReplace) {
		if err := fileSetTx(tx, f.Room, r.ID(), f.Files); err != nil {
			return "", err
		}
	}
	streamsChanged(tx, f.Room)
	if _, err := tx.Exec(`INSERT INTO streams (room, author, epoch, contig) VALUES (?,?,?,?)
		ON CONFLICT (room, author, epoch) DO UPDATE SET contig = excluded.contig`,
		f.Room, r.Author(), f.Epoch, f.Seq); err != nil {
		return "", err
	}
	if err := noteLinks(tx, f, r.Author()); err != nil {
		return "", err
	}
	if err := hook(tx, "put:stream"); err != nil {
		return "", err
	}
	if f.Kind == core.KindWithdraw {

		if err := execNoted(tx, sqlWithdrawMessage, ReasonWithdrawn, f.Room, f.Ref, r.Author()); err != nil {
			return "", err
		}
		if err := execNoted(tx, sqlWithdrawReplaces, ReasonWithdrawn, f.Room, f.Ref, r.Author(), f.Room, f.Ref); err != nil {
			return "", err
		}
		if err := hook(tx, "put:withdrawn"); err != nil {
			return "", err
		}
	}
	if err := resolveDependants(tx, rd, f.Room, r.ID()); err != nil {
		return "", err
	}
	return OutcomeStored, nil
}

func keepFork(tx *sql.Tx, r *core.VerifiedRecord, f core.RecordFields, now time.Time) error {
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM forks WHERE room = ? AND author = ? AND epoch = ? AND seq = ?`,
		f.Room, r.Author(), f.Epoch, f.Seq).Scan(&n); err != nil {
		return err
	}
	if n >= MaxForksPerPosition {
		return nil
	}
	_, err := tx.Exec(`INSERT INTO forks (room, author, epoch, seq, id, hdr, sig, at) VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT DO NOTHING`, f.Room, r.Author(), f.Epoch, f.Seq, r.ID(), r.Header(), r.Sig(), ms(now))
	return err
}

func repair(tx *sql.Tx, rd *Reader, h Held, r *core.VerifiedRecord, o PutOpts) (Outcome, error) {
	if h.Reason != ReasonMissing || r.Body() == nil || !o.MayRead {
		return OutcomeHeld, nil
	}
	f := h.Record.Fields()
	reason, err := reasonFor(rd, r.ID(), r.Author(), f, o, true)
	if err != nil {
		return "", err
	}
	var body []byte
	if reason == ReasonLive {
		body = r.Body()
	}
	if _, err := tx.Exec(`UPDATE records SET body = ?, reason = ? WHERE room = ? AND id = ?`,
		body, reason, f.Room, r.ID()); err != nil {
		return "", err
	}
	noteText(tx, textNote{f.Room, h.Record.Author(), f.Epoch, r.ID(), reason, f.Seq, ms(f.Created)})
	if reason == ReasonLive {
		return OutcomeRepaired, nil
	}
	return OutcomeHeld, nil
}
