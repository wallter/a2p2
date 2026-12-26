// The joining computer's side of an invite, and how that join ended. The inviting
// computer's side is invites.go.

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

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

	Allowance string
}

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
		got.State = JoinAccepted
		return nil
	})
	return got, added, err
}

func insertJoin(tx *sql.Tx, j Join) error {
	_, err := tx.Exec(`INSERT INTO joins (invite, room, label, create_id, role, history, member, admin, addrs, gen,
		expires_at, state, reason, created_at, admin_name, allowance) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		j.Invite, j.Room, j.Label, j.CreateID, j.Role, j.History, j.Member, j.Admin, jsonText(j.Addrs), j.Gen,
		ms(j.Expires), JoinAccepted, "", ms(j.Created), j.AdminName, j.Allowance)
	return err
}

func (s *Store) GetJoin(ctx context.Context, invite string) (Join, error) {
	return getJoin(dbCtx{ctx, s.db}, invite)
}

func (s *Store) EndJoin(ctx context.Context, invite, state, reason string, now time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE joins SET state = ?, reason = ? WHERE invite = ? AND state = ?`,
			state, reason, invite, JoinAccepted)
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
	state, reason, created_at, pinned_gen, admin_name, allowance`

func scanJoin(sc interface{ Scan(...any) error }) (Join, error) {
	var j Join
	var addrs string
	var exp, created int64
	err := sc.Scan(&j.Invite, &j.Room, &j.Label, &j.CreateID, &j.Role, &j.History, &j.Member, &j.Admin, &addrs, &j.Gen,
		&exp, &j.State, &j.Reason, &created, &j.PinnedGen, &j.AdminName, &j.Allowance)
	if errors.Is(err, sql.ErrNoRows) {
		return Join{}, ErrNotFound
	}
	if err != nil {
		return Join{}, err
	}
	j.Addrs, j.Expires, j.Created = parseAddrs(addrs), fromMS(exp), fromMS(created)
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
		_, err = tx.Exec(`UPDATE joins SET pinned_gen = ? WHERE invite = ?`, got, invite)
		return err
	})
	return got, err
}

func parseAddrs(s string) []string {
	var out []string
	_ = json.Unmarshal([]byte(s), &out)
	return out
}
