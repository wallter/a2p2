package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

const (
	AllowRoom = "room"
	AllowJoin = "join"
)

const (
	EndedTime     = "its time was over"
	EndedUsed     = "it was used up"
	EndedStopped  = "a person stopped it"
	EndedReplaced = "a newer permission replaced it"
	EndedClock    = "this computer's clock was set back"
	EndedNetOff   = "a person turned networking off"
	EndedRemoval  = "a person removed a machine from the room"
	EndedLeft     = "the room was left"
)

// byPerson reports whether the person brought the end about: it is no news then.
func byPerson(why string) bool {
	switch why {
	case EndedStopped, EndedReplaced, EndedNetOff, EndedRemoval, EndedLeft, EndedNotInConfig, EndedSignedOut:
		return true
	}
	return false
}

type AllowedUse struct {
	Node string `json:"node"`
	Name string `json:"name,omitempty"`
	Room string `json:"room"`
	By   string `json:"by,omitempty"`
	AtMS int64  `json:"ms"`
}

func (u AllowedUse) At() time.Time { return fromMS(u.AtMS) }

type Allowance struct {
	ID   string
	Kind string
	Room string

	Machines []string
	Places   int
	Used     int

	Net, Listen, NetBase string

	NetRequest, NetOff string
	Created, Expires   time.Time

	Seen  time.Time
	Ended time.Time
	Why   string

	Invites  int
	Refusals int
	Refusal  string
	LetIn    []AllowedUse
	Label    string

	Rev, Dismissed int64
}

func (a Allowance) Open() bool { return a.Ended.IsZero() }

func (a Allowance) Shown() bool { return a.Rev > a.Dismissed }

const allowanceCols = `id, kind, room, machines, places, used, net, listen, net_base, net_request, net_off,
	created, expires, seen, ended, why, invites, refusals, refusal, let_in, label, rev, dismissed`

func scanAllowance(sc interface{ Scan(...any) error }) (Allowance, error) {
	var a Allowance
	var machines, letIn string
	var created, expires, seen, ended int64
	err := sc.Scan(&a.ID, &a.Kind, &a.Room, &machines, &a.Places, &a.Used, &a.Net, &a.Listen, &a.NetBase, &a.NetRequest,
		&a.NetOff, &created, &expires, &seen, &ended, &a.Why, &a.Invites, &a.Refusals, &a.Refusal, &letIn, &a.Label, &a.Rev, &a.Dismissed)
	if errors.Is(err, sql.ErrNoRows) {
		return Allowance{}, ErrNotFound
	}
	if err != nil {
		return Allowance{}, err
	}

	if err := json.Unmarshal([]byte(machines), &a.Machines); err != nil {
		return Allowance{}, err
	}
	if err := json.Unmarshal([]byte(letIn), &a.LetIn); err != nil {
		return Allowance{}, err
	}
	a.Created, a.Expires, a.Seen = fromMS(created), fromMS(expires), fromMS(seen)
	if ended != 0 {
		a.Ended = fromMS(ended)
	}
	return a, nil
}

func getAllowance(q queryRower, id string) (Allowance, error) {
	return scanAllowance(q.QueryRow(`SELECT `+allowanceCols+` FROM allowances WHERE id = ?`, id))
}

func (s *Store) GetAllowance(ctx context.Context, id string) (Allowance, error) {
	return getAllowance(dbCtx{ctx, s.db}, id)
}

func (s *Store) Allowances(ctx context.Context) (out []Allowance, err error) {
	err = s.View(ctx, func(rd *Reader) error {
		out, err = allowances(rd.tx, `ORDER BY rowid DESC`)
		return err
	})
	return out, err
}

func allowances(tx *sql.Tx, where string, args ...any) ([]Allowance, error) {
	rows, err := tx.Query(`SELECT `+allowanceCols+` FROM allowances `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Allowance
	for rows.Next() {
		a, err := scanAllowance(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) HasOpenAllowance(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM allowances WHERE ended = 0`).Scan(&n)
	return n > 0, err
}

func (s *Store) AddAllowance(ctx context.Context, a Allowance) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if a.Kind == AllowRoom {
			if err := checkGen(tx, a.Room, 0); err != nil {
				return err
			}
		}
		if base, err := latestNetwork(tx); err != nil {
			return err
		} else if base != a.NetBase {
			return ErrNetChanged
		}
		machines := jsonText(append([]string{}, a.Machines...))
		where, key := `kind = 'room' AND room = ?`, a.Room
		if a.Kind == AllowJoin {
			where, key = `kind = 'join' AND machines = ?`, machines
		}
		if err := endAllowances(tx, a.Created, EndedReplaced, where, key); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO allowances (id, kind, room, machines, places, net, listen, net_base, created, expires, seen)
			VALUES (?,?,?,?,?,?,?,?,?,?,?)`, a.ID, a.Kind, a.Room, machines, a.Places, a.Net, a.Listen, a.NetBase,
			ms(a.Created), ms(a.Expires), ms(a.Created))
		return err
	})
}

var ErrNetChanged = errors.New("the networking decision changed")

func latestNetwork(tx *sql.Tx) (string, error) {
	var id string
	err := tx.QueryRow(`SELECT id FROM requests WHERE kind = ? AND state = ? ORDER BY rowid DESC LIMIT 1`,
		RequestNetwork, RequestApproved).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// endAllowances ends those for which where holds. After an end by the person
// only a use that the person has not read is still news, and stop prints it.
func endAllowances(tx *sql.Tx, now time.Time, why, where string, args ...any) error {
	_, err := tx.Exec(`UPDATE allowances SET ended = ?, why = ?, rev = rev + 1,
		dismissed = CASE WHEN ? OR ? AND (rev = 1 OR dismissed = rev) THEN rev + 1 ELSE dismissed END WHERE ended = 0 AND `+where,
		append([]any{ms(now), why, why == EndedStopped, byPerson(why)}, args...)...)
	return err
}

func (s *Store) StopAllowances(ctx context.Context, id string, now time.Time) (out []Allowance, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		open, err := allowances(tx, `WHERE ended = 0 AND (? = '' OR id = ?) ORDER BY rowid`, id, id)
		if err != nil {
			return err
		}
		out = out[:0]
		for _, a := range open {
			if err := endAllowances(tx, now, EndedStopped, `id = ?`, a.ID); err != nil {
				return err
			}
			if a, err = getAllowance(tx, a.ID); err != nil {
				return err
			}
			out = append(out, a)
		}
		return nil
	})
	return out, err
}

func (s *Store) DismissAllowance(ctx context.Context, id string, rev int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE allowances SET dismissed = max(dismissed, min(?, rev)) WHERE id = ?`, rev, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) SettleAllowances(ctx context.Context, clock func() time.Time, why func(Allowance, time.Time) string) (ended []Allowance, err error) {
	if open, err := s.HasOpenAllowance(ctx); err != nil || !open {
		return nil, err
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		ended = ended[:0]
		now := clock()
		open, err := allowances(tx, `WHERE ended = 0 ORDER BY rowid`)
		if err != nil {
			return err
		}
		for _, a := range open {
			if w := why(a, now); w != "" {
				if err := endAllowances(tx, now, w, `id = ?`, a.ID); err != nil {
					return err
				}
				if a, err = getAllowance(tx, a.ID); err != nil {
					return err
				}
				ended = append(ended, a)
			} else if now.Sub(a.Seen) >= allowanceSeenEvery {
				if _, err := tx.Exec(`UPDATE allowances SET seen = ? WHERE id = ?`, ms(now), a.ID); err != nil {
					return err
				}
			}
		}
		// The time an open one was last looked at shows in no inbox.
		stateOf(tx).inboxUnchanged = len(ended) == 0
		return nil
	})
	return ended, err
}

const allowanceSeenEvery = 30 * time.Second
