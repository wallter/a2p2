package store

// Short invite codes (Mode P): an invite issued with a 6-symbol code that
// a joiner resolves into the long token at this machine, over pinned
// mutual TLS. This is migration 18; no new table.

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// schemaShortCodes is migration 18. room_invites gains code (canonical, 6
// symbols; ” for an invite without one), code_expires, code_used (the
// code was resolved, which bound the invite to the resolver's key) and
// code_addrs, the addresses the invite's token carries, so that the
// token can be given again byte for byte from them and the secret. The
// unique index covers every retained row, so a code is never reused
// while its invite row exists.
const schemaShortCodes = `
ALTER TABLE room_invites ADD COLUMN code TEXT NOT NULL DEFAULT '';
ALTER TABLE room_invites ADD COLUMN code_expires INTEGER NOT NULL DEFAULT 0;
ALTER TABLE room_invites ADD COLUMN code_used INTEGER NOT NULL DEFAULT 0;
ALTER TABLE room_invites ADD COLUMN code_addrs TEXT NOT NULL DEFAULT '[]';
CREATE UNIQUE INDEX room_invites_code ON room_invites (code) WHERE code != '';
`

// Limits of short codes.
const (
	MaxLiveCodes = 16 // codes not used, not expired and whose invite is still issued
	CodeDraws    = 8  // draws of a fresh code before issuing fails
)

// shortBudgetKey is the meta row holding the global candidate budget: the
// theoretical arrival time (GCRA) of the next candidate, in ms.
const shortBudgetKey = "short_budget_tat"

// Errors of the short code methods.
var (
	ErrTooManyCodes  = errors.New("too many short codes are live on this machine")
	ErrCodeCollision = errors.New("no free short code was drawn")
	ErrShortBudget   = errors.New("the short code budget is spent")
)

// CreateShortInvite stores inv, in state issued, with a code drawn by draw
// that expires at codeExpires, in one transaction; addrs are the addresses
// its token carries. At most MaxLiveCodes codes are live at inv.Created
// (ErrTooManyCodes). A drawn code that any retained invite holds is drawn
// again, at most CodeDraws times in all (ErrCodeCollision). It returns the
// code.
func (s *Store) CreateShortInvite(ctx context.Context, inv Invite, addrs []string, codeExpires time.Time, draw func() string) (code string, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if err := checkGen(tx, inv.Room, 0); err != nil {
			return err
		}
		if err := retireCodes(tx, inv.Created); err != nil {
			return err
		}
		var live int
		if err := tx.QueryRow(`SELECT count(*) FROM room_invites WHERE code != '' AND code_used = 0 AND code_expires > ?
			AND expires_at > ? AND state = ?`, ms(inv.Created), ms(inv.Created), InviteIssued).Scan(&live); err != nil {
			return err
		}
		if live >= MaxLiveCodes {
			return ErrTooManyCodes
		}
		code = ""
		for range CodeDraws {
			c := draw()
			var n int
			if err := tx.QueryRow(`SELECT count(*) FROM room_invites WHERE code = ?`, c).Scan(&n); err != nil {
				return err
			}
			if n == 0 && c != "" {
				code = c
				break
			}
		}
		if code == "" {
			return ErrCodeCollision
		}
		_, err := tx.Exec(`INSERT INTO room_invites (secret_hash, room, role, history, created_at, expires_at, state, secret,
			code, code_expires, code_addrs) VALUES (?,?,?,?,?,?,?,?,?,?,?)`, inv.SecretHash, inv.Room, inv.Role, inv.History,
			ms(inv.Created), ms(inv.Expires), InviteIssued, inv.Secret, code, ms(codeExpires), jsonText(addrs))
		return err
	})
	if err != nil {
		code = ""
	}
	return code, err
}

// ShortBudget is the global candidate budget: one candidate every
// Interval, Burst at once.
type ShortBudget struct {
	Interval time.Duration
	Burst    int
}

// charge takes one candidate from the budget at now, inside tx, the level
// kept in meta so that a restart does not refill it. It reports how long
// until one is free if none is now.
func (b ShortBudget) charge(tx *sql.Tx, now time.Time) (time.Duration, error) {
	var tat int64
	err := tx.QueryRow(`SELECT value FROM meta WHERE key = ?`, shortBudgetKey).Scan(&tat)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	t, iv := ms(now), b.Interval.Milliseconds()
	tol := int64(b.Burst-1) * iv
	// A clock set back past the whole burst restarts the budget, so a
	// wrong clock once cannot lock lookups out for good.
	if tat < t || tat-t > tol+iv {
		tat = t
	}
	if tat-t > tol {
		return time.Duration(tat-t-tol) * time.Millisecond, nil
	}
	_, err = tx.Exec(`INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
		shortBudgetKey, tat+iv)
	return 0, err
}

// Resolved is a short code resolved: its invite (secret included) and
// the addresses its token carries.
type Resolved struct {
	Invite Invite
	Addrs  []string
	Again  bool // the bound key resolved it before: the same answer again
}

// ResolveShortCode resolves code for key, whose composite public key is
// pub, in one transaction, in this order: it charges the global budget b
// before any lookup (ErrShortBudget, with how long until a candidate is
// free); looks code up; checks that neither the invite nor the code has
// expired by clock, read inside the transaction; binds the invite to key, as a first open does; and
// marks the code used. A code already used answers again only to the key
// it bound, while the code is live and the invite can still be opened.
// Anything else is ErrNotFound. The charge is kept whatever the outcome.
func (s *Store) ResolveShortCode(ctx context.Context, code, key string, pub []byte, clock func() time.Time, b ShortBudget) (Resolved, time.Duration, error) {
	var out Resolved
	var wait time.Duration
	found := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		now := clock()
		w, err := b.charge(tx, now)
		if err != nil || w > 0 {
			wait = w
			return err
		}
		if err := retireCodes(tx, now); err != nil {
			return err
		}
		inv, err := getInvite(tx, `i.code = ? AND i.code != ''`, code)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		t := ms(now)
		if inv.Secret == "" || t >= ms(inv.Expires) || t >= ms(inv.CodeExpires) || t < ms(inv.Created) || !inv.Undecided() {
			return nil
		}
		switch {
		case inv.CodeUsed && inv.BoundKey == key && (inv.State == InviteIssued || inv.State == InvitePreviewed):
			out.Again = true
		case inv.CodeUsed, inv.State != InviteIssued, inv.BoundKey != "" && inv.BoundKey != key:
			return nil
		default:
			if pub == nil {
				pub = []byte{}
			}
			if _, err := tx.Exec(`UPDATE room_invites SET bound_key = ?, bound_pub = ?, code_used = 1 WHERE secret_hash = ?`,
				key, pub, inv.SecretHash); err != nil {
				return err
			}
			inv.BoundKey, inv.BoundPub, inv.CodeUsed = key, pub, true
		}
		out.Invite, out.Addrs, found = inv, parseAddrs(inv.CodeAddrs), true
		return nil
	})
	switch {
	case err != nil:
		return Resolved{}, 0, err
	case wait > 0:
		return Resolved{}, wait, ErrShortBudget
	case !found:
		return Resolved{}, 0, ErrNotFound
	}
	return out, 0, nil
}

// retireCodes marks every unused code whose life ended by now as used,
// inside tx, so that a clock set back later cannot bring it back: it no
// longer counts as live, and with no key bound it resolves for nobody.
func retireCodes(tx *sql.Tx, now time.Time) error {
	_, err := tx.Exec(`UPDATE room_invites SET code_used = 1 WHERE code != '' AND code_used = 0 AND code_expires <= ?`, ms(now))
	return err
}

// CancelShortCode revokes the invite holding code and kills the code, in
// one transaction: no lookup finds it from now on, and an open or accept
// of the invite is refused as revoked. An invite already accepted whose
// request still waits for a person is revoked too, and that request
// fails with reason in the same transaction, so a confirmation screen
// left open cannot approve it. ErrNotFound: no invite holds the code.
// ErrInviteState: its request was decided, or the invite was revoked or
// has expired; the code is killed all the same. It returns the invite as
// it was.
func (s *Store) CancelShortCode(ctx context.Context, code, reason string, now time.Time) (inv Invite, err error) {
	late := false
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if inv, err = getInvite(tx, `i.code = ? AND i.code != ''`, code); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE room_invites SET code_used = 1, code_expires = min(code_expires, ?) WHERE secret_hash = ?`,
			ms(now), inv.SecretHash); err != nil {
			return err
		}
		if !inv.Undecided() || !now.Before(inv.Expires) {
			late = true
			return nil
		}
		if _, err := tx.Exec(`UPDATE room_invites SET state = ?, reason = ?, secret = '' WHERE secret_hash = ?`,
			InviteRevoked, reason, inv.SecretHash); err != nil {
			return err
		}
		if inv.Request == "" {
			return nil
		}
		_, err := tx.Exec(`UPDATE requests SET state = ?, reason = ?, decided_at = ? WHERE id = ? AND state = ?`,
			RequestFailed, reason, ms(now), inv.Request, RequestPending)
		return err
	})
	if err == nil && late {
		err = ErrInviteState
	}
	return inv, err
}
