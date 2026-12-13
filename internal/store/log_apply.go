package store

// Applying the log: creating rooms, inserting entries, applying
// batches and access, and placing records under a plan.

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

func roomGen(tx *sql.Tx, room string) (gen int64, left bool, err error) {
	var leftAt int64
	err = tx.QueryRow(`SELECT gen, left_at FROM rooms WHERE id = ?`, room).Scan(&gen, &leftAt)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, ErrNotFound
	}
	return gen, leftAt != 0, err
}

// checkGen fails unless room is held, not left, and (if want is not zero)
// at generation want.
func checkGen(tx *sql.Tx, room string, want int64) error {
	gen, left, err := roomGen(tx, room)
	switch {
	case err != nil:
		return err
	case want != 0 && gen != want:
		return ErrStaleGeneration
	case left:
		return ErrLeft
	}
	return nil
}

// CreateLogRoom records a room this machine holds the log of, with its
// pinned create entry, in one transaction: a new room (created here), or
// one joined (its create from the join preview). A room never seen gets
// generation 1; a room left before gets the next generation and loses its
// tombstone. A room held now is an error. Every registered agent's reading
// starts at the room's current end, which is empty. The create entry is
// the log's first row; members is the member cache.
func (s *Store) CreateLogRoom(ctx context.Context, id, label string, root LogRow, members []RoomMember, now time.Time) (int64, error) {
	var gen int64
	err := s.tx(ctx, func(tx *sql.Tx) (err error) {
		gen, err = createLogRoom(tx, id, label, root, members, now)
		return err
	})
	return gen, err
}

func createLogRoom(tx *sql.Tx, id, label string, root LogRow, members []RoomMember, now time.Time) (int64, error) {
	var gen int64
	g, left, err := roomGen(tx, id)
	switch {
	case errors.Is(err, ErrNotFound):
		gen = 1
		if _, err := tx.Exec(`INSERT INTO rooms (id, label, create_id, gen)
			VALUES (?,?,?,1)`, id, label, root.ID); err != nil {
			return 0, err
		}
	case err != nil:
		return 0, err
	case !left:
		return 0, errors.New("room is held already")
	default:
		gen = g + 1
		if _, err := tx.Exec(`UPDATE rooms SET label = ?, create_id = ?, gen = ?, left_at = 0
			WHERE id = ?`, label, root.ID, gen, id); err != nil {
			return 0, err
		}
	}
	root.State, root.Reason, root.Batch, root.Pos = LogAccepted, "", 0, 0
	if _, err := insertLog(tx, id, root); err != nil {
		return 0, err
	}
	return gen, replaceMembers(tx, id, members)
}

// insertLog stores r with the room's next arrival position, and returns it.
func insertLog(tx *sql.Tx, room string, r LogRow) (int64, error) {
	var arrival int64
	if err := tx.QueryRow(`UPDATE rooms SET arrivals = arrivals + 1 WHERE id = ? RETURNING arrivals`, room).Scan(&arrival); err != nil {
		return 0, err
	}
	_, err := tx.Exec(`INSERT INTO log (room, id, author, seq, bytes, sig, state, reason, batch, batch_pos, arrival)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`, room, r.ID, r.Author, r.Seq, r.Header, r.Sig, r.State, r.Reason, r.Batch, r.Pos, arrival)
	return arrival, err
}

// LogArrival is the arrival position of entry id in room.
func (s *Store) LogArrival(ctx context.Context, room, id string) (int64, error) {
	var a int64
	err := s.db.QueryRowContext(ctx, `SELECT arrival FROM log WHERE room = ? AND id = ?`, room, id).Scan(&a)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return a, err
}

// ApplyLog stores one arrival batch with the dispositions the membership
// machine returned, and everything that follows from it, in one
// transaction (see LogBatch). It returns the batch number given.
func (s *Store) ApplyLog(ctx context.Context, b LogBatch) (int64, error) {
	var batch int64
	err := s.tx(ctx, func(tx *sql.Tx) (err error) {
		batch, err = applyLog(tx, b)
		return err
	})
	return batch, err
}

func applyLog(tx *sql.Tx, b LogBatch) (int64, error) {
	var batch int64
	err := func() error {
		if b.Clock != nil {
			b.Now = b.Clock()
		}
		if err := checkGen(tx, b.Room, b.Gen); err != nil {
			return err
		}
		// The place of a permission first: its rule judges the room as it
		// was before this batch writes the member it lets in.
		if b.Complete != "" && b.Under != nil {
			if err := b.Under.approve(tx, b.Complete); err != nil {
				return err
			}
		} else if b.Complete != "" {
			if err := confirmedByPerson(tx, b.Complete, b.Now); err != nil {
				return err
			}
		}
		if err := tx.QueryRow(`SELECT coalesce(max(batch), 0) + 1 FROM log WHERE room = ?`, b.Room).Scan(&batch); err != nil {
			return err
		}
		for i, r := range b.New {
			r.Batch, r.Pos = batch, i+1
			a, err := insertLog(tx, b.Room, r)
			if err != nil {
				return err
			}
			b.New[i].Arrival = a // seen by the caller once this commits
		}
		if err := hook("log:new"); err != nil {
			return err
		}
		for _, r := range b.Changed {
			if _, err := tx.Exec(`UPDATE log SET state = ?, reason = ? WHERE room = ? AND id = ?`,
				r.State, r.Reason, b.Room, r.ID); err != nil {
				return err
			}
		}
		for _, id := range b.Gone {
			if _, err := tx.Exec(`DELETE FROM log WHERE room = ? AND id = ?`, b.Room, id); err != nil {
				return err
			}
		}
		for _, m := range b.Members {
			if err := putMember(tx, b.Room, m); err != nil {
				return err
			}
		}
		for _, n := range b.MembersGone {
			if _, err := tx.Exec(`DELETE FROM room_members WHERE room = ? AND node = ?`, b.Room, n); err != nil {
				return err
			}
		}
		for _, q := range b.Requests {
			if err := insertRequest(tx, q); err != nil {
				return err
			}
		}
		if b.Complete != "" {
			if err := inviteDeadline(tx, b.Complete, b.Now); err != nil {
				return err
			}
			res, err := tx.Exec(`UPDATE requests SET state = ?, decided_at = ?, entries = ?, reason = '', not_caught_up = ?
				WHERE id = ? AND room = ? AND state = ?`, RequestApproved, ms(b.Now), b.Entries, b.NotCaughtUp, b.Complete, b.Room, RequestPending)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n != 1 {
				return errors.New("request is not pending")
			}
			// A removal the person approved ends what they allowed for the
			// room in advance (D98).
			if err := endAllowances(tx, b.Now, EndedRemoval, `kind = 'room' AND room = ? AND EXISTS
				(SELECT 1 FROM requests WHERE id = ? AND kind = ?)`, b.Room, b.Complete, string(core.EntryRemove)); err != nil {
				return err
			}
		}
		for _, id := range b.Fail {
			if _, err := tx.Exec(`UPDATE requests SET state = ?, reason = ?, decided_at = ? WHERE id = ? AND room = ? AND state = ?`,
				RequestFailed, b.FailReason, ms(b.Now), id, b.Room, RequestPending); err != nil {
				return err
			}
		}
		if err := hook("log:access"); err != nil {
			return err
		}
		if b.Access != nil {
			a, err := b.Access(&Reader{tx: tx})
			if err != nil {
				return err
			}
			if err := applyAccess(tx, b.Room, a); err != nil {
				return err
			}
		}
		return nil
	}()
	return batch, err
}

// applyAccess re-decides text access and seeds cursors (see Access).
func applyAccess(tx *sql.Tx, room string, a Access) error {
	if a.Readable != nil {
		// Expired too: text that becomes hidden reads as not this machine's
		// (before its time), whatever its expiry mark says.
		rows, err := tx.Query(`SELECT id, hdr, sig, reason FROM records WHERE room = ?
			AND reason IN ('live', 'missing', 'not_admitted', 'expired')`, room)
		if err != nil {
			return err
		}
		type change struct {
			id, reason string
			f          core.RecordFields
			author     string
		}
		var changes []change
		for rows.Next() {
			var id, reason string
			var hdr, sig []byte
			if err := rows.Scan(&id, &hdr, &sig, &reason); err != nil {
				rows.Close()
				return err
			}
			r, err := core.RecordFromParts(hdr, sig, nil)
			if err != nil {
				rows.Close()
				return errors.New("stored record does not parse")
			}
			acc, err := a.Readable(r.Author(), r.Fields(), id)
			if err != nil {
				rows.Close()
				return err
			}
			switch {
			case acc == TextHidden && reason != ReasonNotAdmitted:
				changes = append(changes, change{id, ReasonNotAdmitted, r.Fields(), r.Author()})
			case acc == TextUndecided && reason == ReasonLive && hasText(r.Fields().Kind),
				acc != TextHidden && reason == ReasonNotAdmitted && hasText(r.Fields().Kind):
				changes = append(changes, change{id, ReasonMissing, r.Fields(), r.Author()})
			case acc != TextHidden && reason == ReasonNotAdmitted:
				// a kind without text (handled, withdraw) has nothing to
				// repair: it is live again, as the model's setBody says
				changes = append(changes, change{id, ReasonLive, r.Fields(), r.Author()})
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, c := range changes {
			if _, err := tx.Exec(`UPDATE records SET body = NULL, reason = ? WHERE room = ? AND id = ?`,
				c.reason, room, c.id); err != nil {
				return err
			}
			noteText(tx, textNote{room, c.author, c.f.Epoch, c.id, c.reason, c.f.Seq, ms(c.f.Created)})
		}
	}
	if a.Frontier != nil {
		agents, err := registered(tx)
		if err != nil {
			return err
		}
		// The frontier of each stream is worked out once, before seeding:
		// seedCursors takes a plain function.
		ss, err := (&Reader{tx: tx}).Streams(room)
		if err != nil {
			return err
		}
		at := map[[2]string]int64{}
		for _, st := range ss {
			n, err := a.Frontier(st)
			if err != nil {
				return err
			}
			at[[2]string{st.Author, st.Epoch}] = n
		}
		for _, ag := range agents {
			if err := seedCursors(tx, ag, room, func(st Stream) int64 { return at[[2]string{st.Author, st.Epoch}] }); err != nil {
				return err
			}
		}
	}
	return nil
}

func hasText(k core.Kind) bool { return k == core.KindMessage || k == core.KindReplace }

func registered(tx *sql.Tx) ([]string, error) {
	rows, err := tx.Query(`SELECT agent FROM registrations ORDER BY agent`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// RecordPlan is what the membership rules decide about one received
// record, inside the transaction that places it.
type RecordPlan struct {
	// Refuse, if set, is returned and nothing is stored.
	Refuse Outcome
	Now    time.Time
	// Text is whether this machine may hold the record's text; an
	// undecided record is stored without it, as missing (see TextAccess).
	Text TextAccess
	// Access, if set, is applied after the record is stored.
	Access *Access
}

// OutcomeAuthorNotAdmitted: the record's author was never admitted to the
// room in this machine's view, so it is not stored [RM1].
const OutcomeAuthorNotAdmitted Outcome = "author_not_admitted"

// PutRecordPlanned places one verified record as PutRecord does, after
// plan, run over the same transaction, has decided whether it may be
// stored at all and whether this machine may hold its text; then applies
// the plan's Access. gen, if not zero, must be the room's generation.
func (s *Store) PutRecordPlanned(ctx context.Context, r *core.VerifiedRecord, gen int64, plan func(*Reader) (RecordPlan, error)) (Outcome, error) {
	if r == nil || r.ID() == "" {
		return "", ErrUnverified
	}
	var out Outcome
	err := s.tx(ctx, func(tx *sql.Tx) (err error) {
		out, err = putPlanned(tx, r, gen, plan)
		return err
	})
	if err != nil {
		return "", err
	}
	return out, nil
}

func putPlanned(tx *sql.Tx, r *core.VerifiedRecord, gen int64, plan func(*Reader) (RecordPlan, error)) (Outcome, error) {
	room := r.Fields().Room
	if err := checkGen(tx, room, gen); err != nil {
		return "", err
	}
	p, err := plan(&Reader{tx: tx})
	if err != nil {
		return "", err
	}
	if p.Refuse != "" {
		return p.Refuse, nil
	}
	opts, rec := PutOpts{Now: p.Now, MayRead: p.Text != TextHidden, Undecided: p.Text == TextUndecided}, r
	if p.Text == TextUndecided {
		rec = r.WithoutBody()
	}
	out, err := place(tx, rec, opts)
	if err != nil {
		return "", err
	}
	if (out == OutcomeStored || out == OutcomeRepaired) && p.Access != nil {
		return out, applyAccess(tx, room, *p.Access)
	}
	return out, nil
}
