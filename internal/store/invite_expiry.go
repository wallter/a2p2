// Invites whose time is over, and the removal of invite secrets that are no
// longer needed.

package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const ReasonInviteExpired = "the invite expired before it was approved"

func expireRow(tx *sql.Tx, inv Invite, now time.Time) (bool, error) {
	if !inv.Undecided() || now.Before(inv.Expires) {
		return false, nil
	}
	if _, err := tx.Exec(`UPDATE room_invites SET state = ?, secret = '' WHERE secret_hash = ?`, InviteExpired, inv.SecretHash); err != nil {
		return false, err
	}
	if inv.Request != "" {
		if _, err := tx.Exec(`UPDATE requests SET state = ?, reason = ?, decided_at = ? WHERE id = ? AND state = ?`,
			RequestFailed, ReasonInviteExpired, ms(now), inv.Request, RequestPending); err != nil {
			return false, err
		}
	}
	return true, nil
}

func (s *Store) ExpireInvite(ctx context.Context, hash string, now time.Time) (inv Invite, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if inv, err = getInvite(tx, `i.secret_hash = ?`, hash); err != nil {
			return err
		}
		done, err := expireRow(tx, inv, now)
		if done {
			inv, err = getInvite(tx, `i.secret_hash = ?`, hash)
		}
		return err
	})
	return inv, err
}

func (s *Store) ExpireInvites(ctx context.Context, now time.Time) (int, error) {
	var any int

	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM (`+dueInvites+`)`, ms(now), InviteIssued, InvitePreviewed,
		InviteAccepted, RequestPending).Scan(&any); err != nil || any == 0 {
		return 0, err
	}
	var n int
	err := s.tx(ctx, func(tx *sql.Tx) (err error) {
		n, err = expireDue(tx, now)
		return err
	})
	return n, err
}

const dueInvites = `SELECT ` + inviteCols + ` FROM room_invites i LEFT JOIN requests q ON q.id = i.request
	WHERE i.expires_at <= ? AND i.state IN (?, ?, ?) AND coalesce(q.state, '') IN ('', ?)`

func expireDue(tx *sql.Tx, now time.Time) (int, error) {
	rows, err := tx.Query(dueInvites, ms(now), InviteIssued, InvitePreviewed, InviteAccepted, RequestPending)
	if err != nil {
		return 0, err
	}
	var invs []Invite
	for rows.Next() {
		inv, err := scanInvite(rows)
		if err != nil {
			rows.Close()
			return 0, err
		}
		invs = append(invs, inv)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for _, inv := range invs {
		done, err := expireRow(tx, inv, now)
		if err != nil {
			return n, err
		}
		if done {
			n++
		}
	}
	return n, nil
}

func (s *Store) SweepInviteSecrets(ctx context.Context, now time.Time) (int, error) {
	var due bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (`+dueInvites+`) OR
		EXISTS (SELECT 1 FROM room_invites WHERE secret != '' AND state NOT IN (?, ?))`,
		ms(now), InviteIssued, InvitePreviewed, InviteAccepted, RequestPending,
		InviteIssued, InvitePreviewed).Scan(&due); err != nil || !due {
		return 0, err
	}
	var before, after int
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRow(`SELECT count(*) FROM room_invites WHERE secret != ''`).Scan(&before); err != nil {
			return err
		}
		expired, err := expireDue(tx, now)
		if err != nil {
			return err
		}
		// Clearing a used secret shows nowhere.
		stateOf(tx).inboxUnchanged = expired == 0
		if _, err := tx.Exec(`UPDATE room_invites SET secret = '' WHERE secret != '' AND state NOT IN (?, ?)`,
			InviteIssued, InvitePreviewed); err != nil {
			return err
		}
		return tx.QueryRow(`SELECT count(*) FROM room_invites WHERE secret != ''`).Scan(&after)
	})
	return before - after, err
}

func inviteDeadline(tx *sql.Tx, request string, now time.Time) error {
	var exp int64
	err := tx.QueryRow(`SELECT expires_at FROM room_invites WHERE request = ?`, request).Scan(&exp)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return err
	case ms(now) >= exp:
		return ErrInviteExpired
	}
	return nil
}
