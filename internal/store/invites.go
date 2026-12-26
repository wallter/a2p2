// The inviting computer's side of an invite, from its issue to the accept or the
// revoke. The joining computer's side is joins.go.

package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const (
	InviteIssued    = "issued"
	InvitePreviewed = "previewed"
	InviteAccepted  = "accepted"
	InviteExpired   = "expired"
	InviteRevoked   = "revoked"
)

var (
	ErrInviteBound   = errors.New("invite is bound to another key")
	ErrInviteState   = errors.New("invite is not in the state the change needs")
	ErrInviteExpired = errors.New("invite expired")
	ErrInviteTerms   = errors.New("the terms the preview showed no longer hold")
)

type Terms struct {
	Member  bool
	Role    string
	History bool
}

type Invite struct {
	SecretHash string

	Secret string

	BoundPub      []byte
	Room          string
	Role          string
	History       bool
	Created       time.Time
	Expires       time.Time
	BoundKey      string
	State         string
	Request       string
	Shown         Terms
	RequestState  string
	RequestReason string

	Allowance string
	AllowedBy string
}

func (inv Invite) Undecided() bool {
	return (inv.RequestState == "" || inv.RequestState == RequestPending) &&
		(inv.State == InviteIssued || inv.State == InvitePreviewed || inv.State == InviteAccepted)
}

func (s *Store) CreateInvite(ctx context.Context, inv Invite) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := checkGen(tx, inv.Room, 0); err != nil {
			return err
		}
		return insertInvite(tx, inv)
	})
}

func insertInvite(tx *sql.Tx, inv Invite) error {
	_, err := tx.Exec(`INSERT INTO room_invites (secret_hash, room, role, history, created_at, expires_at, state, secret,
		allowance, allowed_by) VALUES (?,?,?,?,?,?,?,?,?,?)`, inv.SecretHash, inv.Room, inv.Role, inv.History, ms(inv.Created),
		ms(inv.Expires), InviteIssued, inv.Secret, inv.Allowance, inv.AllowedBy)
	return err
}

const inviteCols = `i.secret_hash, i.room, i.role, i.history, i.created_at, i.expires_at, i.bound_key,
	i.state, i.request, i.shown_member, i.shown_role, i.shown_history, coalesce(q.state, ''), coalesce(q.reason, ''),
	i.secret, i.bound_pub, i.allowance, i.allowed_by`

func scanInvite(sc interface{ Scan(...any) error }) (Invite, error) {
	var inv Invite
	var created, expires int64
	err := sc.Scan(&inv.SecretHash, &inv.Room, &inv.Role, &inv.History, &created, &expires, &inv.BoundKey,
		&inv.State, &inv.Request, &inv.Shown.Member, &inv.Shown.Role, &inv.Shown.History,
		&inv.RequestState, &inv.RequestReason, &inv.Secret, &inv.BoundPub,
		&inv.Allowance, &inv.AllowedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return Invite{}, ErrNotFound
	}
	if err != nil {
		return Invite{}, err
	}
	inv.Created, inv.Expires = fromMS(created), fromMS(expires)
	return inv, nil
}

func getInvite(q queryRower, where string, arg string) (Invite, error) {
	return scanInvite(q.QueryRow(`SELECT `+inviteCols+` FROM room_invites i LEFT JOIN requests q ON q.id = i.request
		WHERE `+where, arg))
}

func (s *Store) GetInvite(ctx context.Context, hash string) (Invite, error) {
	return getInvite(dbCtx{ctx, s.db}, `i.secret_hash = ?`, hash)
}

func (s *Store) InviteByRequest(ctx context.Context, id string) (Invite, error) {
	if id == "" {
		return Invite{}, ErrNotFound
	}
	return getInvite(dbCtx{ctx, s.db}, `i.request = ?`, id)
}

func (s *Store) OpenInvite(ctx context.Context, hash, key string, pub []byte, shown Terms, clock func() time.Time, may func(Allowance, time.Time) error) (inv Invite, err error) {
	expired := false
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if inv, err = getInvite(tx, `i.secret_hash = ?`, hash); err != nil {
			return err
		}
		now := clock()
		if inv.Allowance != "" && (inv.State == InviteIssued || inv.State == InvitePreviewed) && now.Before(inv.Expires) {
			a, err := getAllowance(tx, inv.Allowance)
			if err != nil {
				return err
			}
			if err := may(a, now); err != nil {
				return err
			}
		}
		if inv.BoundKey != "" && inv.BoundKey != key {
			return ErrInviteBound
		}
		if done, err := expireRow(tx, inv, now); err != nil || done {
			expired = done
			return err
		}
		if inv.State != InviteIssued && inv.State != InvitePreviewed {
			return nil
		}
		if pub == nil {
			pub = []byte{}
		}
		if _, err := tx.Exec(`UPDATE room_invites SET bound_key = ?, bound_pub = ?, state = ?,
			shown_member = ?, shown_role = ?, shown_history = ? WHERE secret_hash = ?`,
			key, pub, InvitePreviewed, shown.Member, shown.Role, shown.History, hash); err != nil {
			return err
		}
		inv.BoundKey, inv.BoundPub, inv.State, inv.Shown = key, pub, InvitePreviewed, shown
		return nil
	})
	if err == nil && expired {
		err = ErrInviteExpired
	}
	return inv, err
}

func (s *Store) AcceptInvite(ctx context.Context, hash, key string, pub []byte, now Terms, q Request, clock func() time.Time) error {
	expired := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		inv, err := getInvite(tx, `i.secret_hash = ?`, hash)
		if err != nil {
			return err
		}
		if done, err := expireRow(tx, inv, clock()); err != nil || done {
			expired = done
			return err
		}
		switch {
		case inv.BoundKey != key:
			return ErrInviteBound
		case inv.State != InvitePreviewed:
			return ErrInviteState
		case inv.Shown != now:
			return ErrInviteTerms
		}
		if err := checkGen(tx, inv.Room, 0); err != nil {
			return err
		}
		if err := insertRequest(tx, q); err != nil {
			return err
		}
		if pub == nil {
			pub = inv.BoundPub
		}
		_, err = tx.Exec(`UPDATE room_invites SET state = ?, request = ?, bound_pub = ?, secret = ''
			WHERE secret_hash = ?`, InviteAccepted, q.ID, pub, hash)
		return err
	})
	if err == nil && expired {
		err = ErrInviteExpired
	}
	return err
}

func (s *Store) RevokeInvite(ctx context.Context, hash string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE room_invites SET state = ?, secret = '' WHERE secret_hash = ? AND state IN (?, ?)`,
			InviteRevoked, hash, InviteIssued, InvitePreviewed)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrInviteState
		}
		return nil
	})
}
