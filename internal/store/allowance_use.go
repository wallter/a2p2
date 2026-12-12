package store

// The acts done under a permission (D98). Each checks the permission, does
// the act and counts it in one transaction: the rule given runs over facts
// read there, and an error from it writes nothing.

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// AllowanceFacts are what a rule judges, read inside the act's
// transaction. Only the fields the act has are set.
type AllowanceFacts struct {
	Allowance Allowance
	Now       time.Time
	// OpenInvites counts the invites made under it that are undecided and
	// not expired.
	OpenInvites int
	// Decision is the id of the networking decision in force.
	Decision string
	// Joining: a join accepted under it has no outcome yet.
	Joining bool
	// Invite and Request are those of the join to approve, and Recorded
	// whether the room's member cache has ever had its machine.
	Invite   Invite
	Request  Request
	Recorded bool
}

// Under names the permission an act is done under, the agent label that
// asked, and the rule. Clock is read inside the transaction.
type Under struct {
	ID    string
	By    string
	Clock func() time.Time
	Check func(AllowanceFacts) error
}

// facts reads the permission and the facts every act needs.
func (u *Under) facts(tx *sql.Tx) (AllowanceFacts, error) {
	var f AllowanceFacts
	var err error
	if f.Allowance, err = getAllowance(tx, u.ID); err != nil {
		return f, err
	}
	f.Now = u.Clock()
	if f.Decision, err = latestNetwork(tx); err != nil {
		return f, err
	}
	if err := tx.QueryRow(`SELECT count(*) FROM room_invites i LEFT JOIN requests q ON q.id = i.request
		WHERE i.allowance = ? AND i.expires_at > ? AND i.state IN (?, ?, ?) AND coalesce(q.state, '') IN ('', ?)`,
		u.ID, ms(f.Now), InviteIssued, InvitePreviewed, InviteAccepted, RequestPending).Scan(&f.OpenInvites); err != nil {
		return f, err
	}
	var n int
	err = tx.QueryRow(`SELECT count(*) FROM joins WHERE allowance = ? AND state = ?`, u.ID, JoinAccepted).Scan(&n)
	f.Joining = n > 0
	return f, err
}

// used notes, in the act's transaction, who acted and the time seen, with
// what else set changes.
func (u *Under) used(tx *sql.Tx, now time.Time, set string, args ...any) error {
	if set != "" {
		set = ", " + set
	}
	_, err := tx.Exec(`UPDATE allowances SET label = ?, seen = max(seen, ?)`+set+` WHERE id = ?`,
		append(append([]any{u.By, ms(now)}, args...), u.ID)...)
	return err
}

// CreateAllowedInvite is CreateInvite under a permission: the invite
// carries its id and the agent's label.
func (s *Store) CreateAllowedInvite(ctx context.Context, inv Invite, u Under) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		f, err := u.facts(tx)
		if err != nil {
			return err
		}
		f.Invite = inv
		if err := u.Check(f); err != nil {
			return err
		}
		inv.Allowance, inv.AllowedBy = u.ID, u.By
		if err := insertInvite(tx, inv); err != nil {
			return err
		}
		return u.used(tx, f.Now, `invites = invites + 1, rev = rev + 1`)
	})
}

// RecordAllowedDecision is RecordDecision of a networking decision made
// under a permission, which then can make no other.
func (s *Store) RecordAllowedDecision(ctx context.Context, q Request, u Under) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		f, err := u.facts(tx)
		if err != nil {
			return err
		}
		f.Request = q
		if err := u.Check(f); err != nil {
			return err
		}
		q.Allowance, q.AllowedBy = u.ID, u.By
		if err := insertDecision(tx, q); err != nil {
			return err
		}
		return u.used(tx, f.Now, `net_request = ?, rev = rev + 1`, q.ID)
	})
}

// NetworkTaken is a permission that ended unused after it turned
// networking on, with what may still need that networking.
type NetworkTaken struct {
	Allowance Allowance
	// Decision is the networking decision in force.
	Decision string
	// Until is when the last computer waiting here to be let in under any
	// stops waiting (its invite's expiry); zero when none is.
	Until time.Time
	// Needed: a join accepted under any has no outcome yet, which only the
	// admin machine knows, also after the invite expired; or another
	// permission is open, which counts on networking as it is, or was used
	// since this one was given. Once that changes, it is looked at again.
	Needed bool
}

// TakeBackNetwork records q, which turns networking off, if the rule
// (node.mayTakeBack) says so of a permission that ended unused. It returns
// that permission's id, or "".
func (s *Store) TakeBackNetwork(ctx context.Context, q Request, clock func() time.Time, rule func(NetworkTaken, time.Time) bool) (id string, err error) {
	const taken = `ended != 0 AND used = 0 AND net_request != '' AND net_off = ''`
	// Most calls find nothing: look first, outside a write transaction.
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM allowances WHERE `+taken).Scan(&n); err != nil || n == 0 {
		return "", err
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		id = ""
		now := clock()
		decision, err := latestNetwork(tx)
		if err != nil {
			return err
		}
		as, err := allowances(tx, `WHERE `+taken+` ORDER BY rowid`)
		if err != nil {
			return err
		}
		for _, a := range as {
			x := NetworkTaken{Allowance: a, Decision: decision}
			var until int64
			if err := tx.QueryRow(`SELECT coalesce((SELECT max(i.expires_at) FROM room_invites i JOIN requests q ON q.id = i.request
					WHERE i.allowance != '' AND q.state = ?2), 0),
				EXISTS (SELECT 1 FROM joins WHERE allowance != '' AND state = ?3) OR
				EXISTS (SELECT 1 FROM allowances b WHERE b.id != ?1 AND b.ended = 0) OR
				EXISTS (SELECT 1 FROM allowances b, json_each(b.let_in) x WHERE b.id != ?1
					AND json_extract(x.value, '$.ms') >= ?4)`,
				a.ID, RequestPending, JoinAccepted, ms(a.Created)).Scan(&until, &x.Needed); err != nil {
				return err
			}
			if until != 0 {
				x.Until = fromMS(until)
			}
			if !rule(x, now) {
				continue
			}
			id, q.Allowance = a.ID, a.ID
			if err := insertDecision(tx, q); err != nil {
				return err
			}
			_, err := tx.Exec(`UPDATE allowances SET net_off = ?, rev = rev + 1 WHERE id = ?`, q.ID, a.ID)
			return err
		}
		return nil
	})
	return id, err
}

// RefuseAllowance notes that something asked under permission id was
// refused, with why, so that the person sees it; also of an ended one, the
// record outlives the permission. again: the same join is being decided
// again, so the same answer is not noted twice.
func (s *Store) RefuseAllowance(ctx context.Context, id, why string, again bool) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE allowances SET refusals = refusals + 1, refusal = ?, rev = rev + 1
			WHERE id = ? AND NOT (? AND refusal = ?)`, why, id, again, why)
		return err
	})
}

// CheckAllowance runs u's rule over the facts that hold now and writes
// nothing: for what must be refused before anything is dialled.
func (s *Store) CheckAllowance(ctx context.Context, u Under) error {
	return s.View(ctx, func(rd *Reader) error {
		f, err := u.facts(rd.tx)
		if err != nil {
			return err
		}
		return u.Check(f)
	})
}

// approvalFacts are the facts of approving request id under u, read in tx.
func (u *Under) approvalFacts(tx *sql.Tx, id string) (AllowanceFacts, error) {
	f, err := u.facts(tx)
	if err != nil {
		return f, err
	}
	if f.Request, err = scanRequest(tx.QueryRow(`SELECT `+requestCols+` FROM requests WHERE id = ?`, id)); err != nil {
		return f, err
	}
	if f.Invite, err = getInvite(tx, `i.request = ?`, id); err != nil {
		return f, err
	}
	var n int
	err = tx.QueryRow(`SELECT count(*) FROM room_members WHERE room = ? AND node = ?`, f.Request.Room, f.Request.Node).Scan(&n)
	f.Recorded = n > 0
	return f, err
}

// CheckApproval runs u's rule over the approval of request id and writes
// nothing: so that nothing is signed for a join that would be refused.
// ApplyLog runs it again in the transaction that approves.
func (s *Store) CheckApproval(ctx context.Context, id string, u Under) error {
	return s.View(ctx, func(rd *Reader) error {
		f, err := u.approvalFacts(rd.tx, id)
		if err != nil {
			return err
		}
		return u.Check(f)
	})
}

// approve checks and counts, inside applyLog, the approval of request id
// under u: the place is taken here and nowhere before.
func (u *Under) approve(tx *sql.Tx, id string) error {
	f, err := u.approvalFacts(tx, id)
	if err != nil {
		return err
	}
	if err := u.Check(f); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE requests SET allowance = ?, allowed_by = ? WHERE id = ?`, u.ID, u.By, id); err != nil {
		return err
	}
	return takePlace(tx, f.Allowance, AllowedUse{Node: f.Request.Node, Name: f.Request.Name, Room: f.Request.Room, By: u.By, AtMS: ms(f.Now)}, f.Now)
}

// confirmedByPerson counts, inside applyLog, a machine a person let in
// themselves although its invite was made under a permission: it has the
// place that invite was for, so no other machine gets it as well.
func confirmedByPerson(tx *sql.Tx, id string, now time.Time) error {
	q, err := scanRequest(tx.QueryRow(`SELECT `+requestCols+` FROM requests WHERE id = ?`, id))
	if err != nil {
		return err
	}
	inv, err := getInvite(tx, `i.request = ?`, id)
	if errors.Is(err, ErrNotFound) || err == nil && inv.Allowance == "" {
		return nil
	}
	if err != nil {
		return err
	}
	a, err := getAllowance(tx, inv.Allowance)
	if err != nil {
		return err
	}
	return takePlace(tx, a, AllowedUse{Node: q.Node, Name: q.Name, Room: q.Room, AtMS: ms(now)}, now)
}

// takePlace counts one place of a as used for x, and ends a when it was
// the last. Nothing gives a place back.
func takePlace(tx *sql.Tx, a Allowance, x AllowedUse, now time.Time) error {
	if _, err := tx.Exec(`UPDATE allowances SET used = used + 1, let_in = ?, rev = rev + 1, seen = max(seen, ?) WHERE id = ?`,
		jsonText(append(a.LetIn, x)), ms(now), a.ID); err != nil {
		return err
	}
	return endAllowances(tx, now, EndedUsed, `id = ? AND used >= places`, a.ID)
}

// AddAllowedJoin is AddJoin under a permission. The place is taken when
// the join completes (EndJoin), so one the admin machine refuses, or
// whose invite expires, leaves it free; while a join is in progress no
// other is accepted.
func (s *Store) AddAllowedJoin(ctx context.Context, j Join, u Under) (got Join, added bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if got, err = getJoin(tx, j.Invite); err == nil {
			return nil // accepted before: followed, never counted again
		} else if !errors.Is(err, ErrNotFound) {
			return err
		}
		f, err := u.facts(tx)
		if err != nil {
			return err
		}
		if err := u.Check(f); err != nil {
			return err
		}
		j.Allowance = u.ID
		if err := insertJoin(tx, j); err != nil {
			return err
		}
		got, added = j, true
		got.State, got.Updated = JoinAccepted, j.Created
		return u.used(tx, f.Now, "")
	})
	return got, added, err
}

// joinDone records in the permission join j was accepted under, inside
// EndJoin, how it ended: it has its place once the admin machine let this
// one in (also when it removed it before the log was fetched), and is a
// refusal otherwise.
func joinDone(tx *sql.Tx, j Join, state string, now time.Time) error {
	if j.Allowance == "" {
		return nil
	}
	if state != JoinSigned && state != JoinRemoved {
		why := "the join ended: " + j.Reason
		_, err := tx.Exec(`UPDATE allowances SET refusals = refusals + 1, refusal = ?, rev = rev + 1 WHERE id = ?`, why, j.Allowance)
		return err
	}
	a, err := getAllowance(tx, j.Allowance)
	if err != nil {
		return err
	}
	return takePlace(tx, a, AllowedUse{Node: j.Admin, Name: j.AdminName, Room: j.Room, By: a.Label, AtMS: ms(now)}, now)
}

// PendingAllowed lists the requests waiting for a person whose invite was
// made under a permission, oldest first, with that invite.
func (s *Store) PendingAllowed(ctx context.Context) ([]Invite, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+inviteCols+` FROM room_invites i JOIN requests q ON q.id = i.request
		WHERE i.allowance != '' AND q.state = ? ORDER BY q.created_at, q.rowid`, RequestPending)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Invite
	for rows.Next() {
		inv, err := scanInvite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}
