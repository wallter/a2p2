package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type AllowanceFacts struct {
	Allowance Allowance
	Now       time.Time

	OpenInvites int

	Decision string

	Joining bool

	Invite   Invite
	Request  Request
	Recorded bool
}

type Under struct {
	ID    string
	By    string
	Clock func() time.Time
	Check func(AllowanceFacts) error
}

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

func (u *Under) used(tx *sql.Tx, now time.Time, set string, args ...any) error {
	if set != "" {
		set = ", " + set
	}
	_, err := tx.Exec(`UPDATE allowances SET label = ?, seen = max(seen, ?)`+set+` WHERE id = ?`,
		append(append([]any{u.By, ms(now)}, args...), u.ID)...)
	return err
}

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

type NetworkTaken struct {
	Allowance Allowance

	Decision string

	Until time.Time

	Needed bool
}

func (s *Store) TakeBackNetwork(ctx context.Context, q Request, clock func() time.Time, rule func(NetworkTaken, time.Time) bool) (id string, err error) {
	// An ended permission the rule turns down stays for good: look before writing.
	err = s.View(ctx, func(rd *Reader) (err error) {
		id, err = networkToTakeBack(rd.tx, clock(), rule)
		return err
	})
	if err != nil || id == "" {
		return "", err
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if id, err = networkToTakeBack(tx, clock(), rule); err != nil || id == "" {
			return err
		}
		q.Allowance = id
		if err := insertDecision(tx, q); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE allowances SET net_off = ? WHERE id = ?`, q.ID, id)
		return err
	})
	return id, err
}

// networkToTakeBack names the first ended, unused permission whose networking
// the rule turns off again, or none.
func networkToTakeBack(tx *sql.Tx, now time.Time, rule func(NetworkTaken, time.Time) bool) (string, error) {
	const taken = `ended != 0 AND used = 0 AND net_request != '' AND net_off = ''`

	as, err := allowances(tx, `WHERE `+taken+` ORDER BY rowid`)
	if err != nil || len(as) == 0 {
		return "", err
	}
	decision, err := latestNetwork(tx)
	if err != nil {
		return "", err
	}
	for _, a := range as {
		x := NetworkTaken{Allowance: a, Decision: decision}
		var until int64
		if err := tx.QueryRow(`SELECT coalesce((SELECT max(i.expires_at) FROM room_invites i JOIN requests q ON q.id = i.request
				WHERE i.allowance IN (SELECT id FROM allowances WHERE kind != 'pair') AND q.state = ?2), 0),
			EXISTS (SELECT 1 FROM joins WHERE allowance IN (SELECT id FROM allowances WHERE kind != 'pair') AND state = ?3) OR
			EXISTS (SELECT 1 FROM allowances b WHERE b.id != ?1 AND b.kind != 'pair' AND b.ended = 0) OR
			EXISTS (SELECT 1 FROM allowances b, json_each(b.let_in) x WHERE b.id != ?1 AND b.kind != 'pair'
				AND json_extract(x.value, '$.ms') >= ?4)`,
			a.ID, RequestPending, JoinAccepted, ms(a.Created)).Scan(&until, &x.Needed); err != nil {
			return "", err
		}
		if until != 0 {
			x.Until = fromMS(until)
		}
		if rule(x, now) {
			return a.ID, nil
		}
	}
	return "", nil
}

func (s *Store) RefuseAllowance(ctx context.Context, id, why string, again bool) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE allowances SET refusals = refusals + 1, refusal = ?, rev = rev + 1
			WHERE id = ? AND NOT (? AND refusal = ?)`, why, id, again, why)
		return err
	})
}

func (s *Store) CheckAllowance(ctx context.Context, u Under) error {
	return s.View(ctx, func(rd *Reader) error {
		f, err := u.facts(rd.tx)
		if err != nil {
			return err
		}
		return u.Check(f)
	})
}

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

func (s *Store) CheckApproval(ctx context.Context, id string, u Under) error {
	return s.View(ctx, func(rd *Reader) error {
		f, err := u.approvalFacts(rd.tx, id)
		if err != nil {
			return err
		}
		return u.Check(f)
	})
}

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

func takePlace(tx *sql.Tx, a Allowance, x AllowedUse, now time.Time) error {
	uses := append(a.LetIn, x)
	if a.Kind == AllowPair && len(uses) > 10 {
		uses = uses[len(uses)-10:]
	}
	if _, err := tx.Exec(`UPDATE allowances SET used = used + 1, let_in = ?, rev = rev + 1, seen = max(seen, ?) WHERE id = ?`,
		jsonText(uses), ms(now), a.ID); err != nil {
		return err
	}
	if a.Kind == AllowPair {
		return nil
	}
	return endAllowances(tx, now, EndedUsed, `id = ? AND used >= places`, a.ID)
}

func (s *Store) AddAllowedJoin(ctx context.Context, j Join, u Under) (got Join, added bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if got, err = getJoin(tx, j.Invite); err == nil {
			return nil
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
		got.State = JoinAccepted
		return u.used(tx, f.Now, "")
	})
	return got, added, err
}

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
