package store

import (
	"context"
	"database/sql"
	"encoding/json"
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

const ReasonInviteExpired = "the invite expired before it was approved"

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
	Name          string
	Addrs         []string
	State         string
	Request       string
	Reason        string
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

const inviteCols = `i.secret_hash, i.room, i.role, i.history, i.created_at, i.expires_at, i.bound_key, i.name, i.addrs,
	i.state, i.request, i.reason, i.shown_member, i.shown_role, i.shown_history, coalesce(q.state, ''), coalesce(q.reason, ''),
	i.secret, i.bound_pub, i.allowance, i.allowed_by`

func scanInvite(sc interface{ Scan(...any) error }) (Invite, error) {
	var inv Invite
	var created, expires int64
	var addrs string
	err := sc.Scan(&inv.SecretHash, &inv.Room, &inv.Role, &inv.History, &created, &expires, &inv.BoundKey, &inv.Name,
		&addrs, &inv.State, &inv.Request, &inv.Reason, &inv.Shown.Member, &inv.Shown.Role, &inv.Shown.History,
		&inv.RequestState, &inv.RequestReason, &inv.Secret, &inv.BoundPub,
		&inv.Allowance, &inv.AllowedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return Invite{}, ErrNotFound
	}
	if err != nil {
		return Invite{}, err
	}
	inv.Created, inv.Expires, inv.Addrs = fromMS(created), fromMS(expires), parseAddrs(addrs)
	return inv, nil
}

type queryRower interface {
	QueryRow(string, ...any) *sql.Row
}

func getInvite(q queryRower, where string, arg string) (Invite, error) {
	return scanInvite(q.QueryRow(`SELECT `+inviteCols+` FROM room_invites i LEFT JOIN requests q ON q.id = i.request
		WHERE `+where, arg))
}

type dbCtx struct {
	ctx context.Context
	db  *sql.DB
}

func (d dbCtx) QueryRow(q string, args ...any) *sql.Row {
	return d.db.QueryRowContext(d.ctx, q, args...)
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

func (s *Store) OpenInvite(ctx context.Context, hash, key string, pub []byte, name string, addrs []string, shown Terms, clock func() time.Time, may func(Allowance, time.Time) error) (inv Invite, err error) {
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
		if _, err := tx.Exec(`UPDATE room_invites SET bound_key = ?, bound_pub = ?, name = ?, addrs = ?, state = ?,
			shown_member = ?, shown_role = ?, shown_history = ? WHERE secret_hash = ?`,
			key, pub, name, jsonText(addrs), InvitePreviewed, shown.Member, shown.Role, shown.History, hash); err != nil {
			return err
		}
		inv.BoundKey, inv.BoundPub, inv.Name, inv.Addrs, inv.State, inv.Shown = key, pub, name, addrs, InvitePreviewed, shown
		return nil
	})
	if err == nil && expired {
		err = ErrInviteExpired
	}
	return inv, err
}

func (s *Store) AcceptInvite(ctx context.Context, hash, key string, pub []byte, name string, addrs []string, now Terms, q Request, clock func() time.Time) error {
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
		_, err = tx.Exec(`UPDATE room_invites SET state = ?, request = ?, name = ?, addrs = ?, bound_pub = ?, secret = ''
			WHERE secret_hash = ?`, InviteAccepted, q.ID, name, jsonText(addrs), pub, hash)
		return err
	})
	if err == nil && expired {
		err = ErrInviteExpired
	}
	return err
}

func (s *Store) RevokeInvite(ctx context.Context, hash, reason string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE room_invites SET state = ?, reason = ?, secret = '' WHERE secret_hash = ? AND state IN (?, ?)`,
			InviteRevoked, reason, hash, InviteIssued, InvitePreviewed)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrInviteState
		}
		return nil
	})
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

const (
	JoinAccepted = "accepted"
	JoinSigned   = "signed"
	JoinRefused  = "refused"
	JoinExpired  = "expired"
	JoinRemoved  = "removed"
	JoinLeft     = "left"
)

type Join struct {
	Invite   string
	Room     string
	Label    string
	CreateID string
	Role     string
	History  bool
	Member   bool
	Admin    string

	AdminName string
	Addrs     []string
	Gen       int64

	PinnedGen int64
	Expires   time.Time
	State     string
	Reason    string
	Created   time.Time
	Updated   time.Time

	Allowance string
}

func (j Join) Terms() Terms { return Terms{Member: j.Member, Role: j.Role, History: j.History} }

func (s *Store) AddJoin(ctx context.Context, j Join) (got Join, added bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if got, err = getJoin(tx, j.Invite); err == nil {
			return nil
		} else if !errors.Is(err, ErrNotFound) {
			return err
		}
		if err := insertJoin(tx, j); err != nil {
			return err
		}
		got, added = j, true
		got.State, got.Updated = JoinAccepted, j.Created
		return nil
	})
	return got, added, err
}

func insertJoin(tx *sql.Tx, j Join) error {
	_, err := tx.Exec(`INSERT INTO joins (invite, room, label, create_id, role, history, member, admin, addrs, gen,
		expires_at, state, reason, created_at, updated_at, admin_name, allowance) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		j.Invite, j.Room, j.Label, j.CreateID, j.Role, j.History, j.Member, j.Admin, jsonText(j.Addrs), j.Gen,
		ms(j.Expires), JoinAccepted, "", ms(j.Created), ms(j.Created), j.AdminName, j.Allowance)
	return err
}

func (s *Store) GetJoin(ctx context.Context, invite string) (Join, error) {
	return getJoin(dbCtx{ctx, s.db}, invite)
}

func (s *Store) EndJoin(ctx context.Context, invite, state, reason string, now time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE joins SET state = ?, reason = ?, updated_at = ? WHERE invite = ? AND state = ?`,
			state, reason, ms(now), invite, JoinAccepted)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
		j, err := getJoin(tx, invite)
		if err != nil {
			return err
		}
		return joinDone(tx, j, state, now)
	})
}

const joinCols = `invite, room, label, create_id, role, history, member, admin, addrs, gen, expires_at,
	state, reason, created_at, updated_at, pinned_gen, admin_name, allowance`

func scanJoin(sc interface{ Scan(...any) error }) (Join, error) {
	var j Join
	var addrs string
	var exp, created, updated int64
	err := sc.Scan(&j.Invite, &j.Room, &j.Label, &j.CreateID, &j.Role, &j.History, &j.Member, &j.Admin, &addrs, &j.Gen,
		&exp, &j.State, &j.Reason, &created, &updated, &j.PinnedGen, &j.AdminName, &j.Allowance)
	if errors.Is(err, sql.ErrNoRows) {
		return Join{}, ErrNotFound
	}
	if err != nil {
		return Join{}, err
	}
	j.Addrs, j.Expires, j.Created, j.Updated = parseAddrs(addrs), fromMS(exp), fromMS(created), fromMS(updated)
	return j, nil
}

func getJoin(q queryRower, invite string) (Join, error) {
	return scanJoin(q.QueryRow(`SELECT `+joinCols+` FROM joins WHERE invite = ?`, invite))
}

func (s *Store) Joins(ctx context.Context, state string) ([]Join, error) {

	version := s.Changes() + 1
	prior := s.noPendingJoins.Load()
	if state == JoinAccepted && prior == version {
		return nil, ctx.Err()
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+joinCols+` FROM joins WHERE (? = '' OR state = ?)
		ORDER BY created_at, invite`, state, state)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Join
	for rows.Next() {
		j, err := scanJoin(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if state == JoinAccepted && len(out) == 0 && prior >= 0 {
		s.noPendingJoins.CompareAndSwap(prior, version)
	}
	return out, nil
}

func (s *Store) AdminNames(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT admin, admin_name FROM joins WHERE admin_name != ''
		ORDER BY created_at, invite`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var a, n string
		if err := rows.Scan(&a, &n); err != nil {
			return nil, err
		}
		out[a] = n
	}
	return out, rows.Err()
}

func (s *Store) JoinLogRoom(ctx context.Context, invite string, gen int64, label string, root LogRow, members []RoomMember, now time.Time) (int64, error) {
	var got int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		j, err := getJoin(tx, invite)
		if errors.Is(err, ErrNotFound) || err == nil && (j.State != JoinAccepted || j.PinnedGen != 0) {
			return ErrStaleGeneration
		} else if err != nil {
			return err
		}
		g, left, err := roomGen(tx, j.Room)
		switch {
		case errors.Is(err, ErrNotFound):
			g = 0
		case err != nil:
			return err
		case !left:
			return ErrStaleGeneration
		}
		if g != gen {
			return ErrStaleGeneration
		}
		if got, err = createLogRoom(tx, j.Room, label, root, members, now); err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE joins SET pinned_gen = ?, updated_at = ? WHERE invite = ?`, got, ms(now), invite)
		return err
	})
	return got, err
}

func (s *Store) RoomGen(ctx context.Context, room string) (gen int64, held bool, err error) {
	var leftAt int64
	var create string
	err = s.db.QueryRowContext(ctx, `SELECT gen, left_at, create_id FROM rooms WHERE id = ?`, room).Scan(&gen, &leftAt, &create)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return gen, err == nil && leftAt == 0 && create != "", err
}

func parseAddrs(s string) []string {
	var out []string
	_ = json.Unmarshal([]byte(s), &out)
	return out
}
