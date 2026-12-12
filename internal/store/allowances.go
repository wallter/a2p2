package store

// Setup permissions (D98): what a person allowed in advance, at a
// terminal, so that an agent can connect two computers while the person is
// away. One table, allowances, local only: no row is ever sent. What may
// happen under a permission is decided by one pure function per act in
// internal/node (allow_rules.go), which this package calls inside the
// transaction that does the act (allowance_use.go).

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// allowancesStep is migration 21 (D98). allowances: one row per
// permission, kept after it ended, as the record of what it was used for.
// The columns added to room_invites, requests and joins name the
// permission an invite, a decision or a join was made under ("" for
// none), and the label of the agent that used it.
const allowancesStep = `
CREATE TABLE allowances (
	id          TEXT PRIMARY KEY,
	kind        TEXT NOT NULL,
	room        TEXT NOT NULL,
	machines    TEXT NOT NULL,
	places      INTEGER NOT NULL,
	used        INTEGER NOT NULL DEFAULT 0,
	net         TEXT NOT NULL,
	listen      TEXT NOT NULL,
	net_base    TEXT NOT NULL,
	net_request TEXT NOT NULL DEFAULT '',
	net_off     TEXT NOT NULL DEFAULT '',
	created     INTEGER NOT NULL,
	expires     INTEGER NOT NULL,
	seen        INTEGER NOT NULL,
	ended       INTEGER NOT NULL DEFAULT 0,
	why         TEXT NOT NULL DEFAULT '',
	invites     INTEGER NOT NULL DEFAULT 0,
	refusals    INTEGER NOT NULL DEFAULT 0,
	refusal     TEXT NOT NULL DEFAULT '',
	let_in      TEXT NOT NULL DEFAULT '[]',
	label       TEXT NOT NULL DEFAULT '',
	rev         INTEGER NOT NULL DEFAULT 1,
	dismissed   INTEGER NOT NULL DEFAULT 0
);
ALTER TABLE room_invites ADD COLUMN allowance TEXT NOT NULL DEFAULT '';
ALTER TABLE room_invites ADD COLUMN allowed_by TEXT NOT NULL DEFAULT '';
CREATE INDEX room_invites_allowance ON room_invites (allowance) WHERE allowance != '';
ALTER TABLE requests ADD COLUMN allowance TEXT NOT NULL DEFAULT '';
ALTER TABLE requests ADD COLUMN allowed_by TEXT NOT NULL DEFAULT '';
ALTER TABLE joins ADD COLUMN allowance TEXT NOT NULL DEFAULT '';
CREATE INDEX joins_allowance ON joins (allowance) WHERE allowance != '';
`

// Kinds of a permission: on the computer with the room, or on the one
// that joins.
const (
	AllowRoom = "room"
	AllowJoin = "join"
)

// Why a permission ended (Allowance.Why).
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

// AllowedUse is one use of a permission's places: on the computer with the
// room, the machine let in; on the one that joins, the admin machine and
// the room joined.
type AllowedUse struct {
	Node string `json:"node"`
	Name string `json:"name,omitempty"`
	Room string `json:"room"`
	By   string `json:"by,omitempty"` // the agent label that acted, which proves nothing; "" for a person
	AtMS int64  `json:"ms"`
}

// At is when the place was taken.
func (u AllowedUse) At() time.Time { return fromMS(u.AtMS) }

// Allowance is one permission and the record of its use.
type Allowance struct {
	ID   string
	Kind string // AllowRoom or AllowJoin
	Room string // the room's id; empty for a join
	// Machines are the full node ids it is limited to: the machines that
	// may join, or, for a join, the one admin machine. Empty: not named.
	Machines []string
	Places   int
	Used     int
	// Net is the networking state it may turn on, "" for none, and Listen
	// the address with it. NetBase is the networking decision in force
	// when it was given: after any other, it may change nothing.
	Net, Listen, NetBase string
	// NetRequest is the decision made under it, and NetOff the one that
	// took that back when it ended unused.
	NetRequest, NetOff string
	Created, Expires   time.Time
	// Seen is the latest time of day noticed while it was open.
	Seen  time.Time
	Ended time.Time // zero while open
	Why   string    // why it ended

	Invites  int
	Refusals int
	Refusal  string // the latest refusal, in words
	LetIn    []AllowedUse
	Label    string // the agent label that used it last
	// Rev grows with each thing a person should see; Dismissed is the one
	// the person dismissed last. The record is shown while Rev is larger.
	Rev, Dismissed int64
}

// Open reports whether the permission has not ended, as recorded: whether
// its time is over now is for the rules (node.allowanceState).
func (a Allowance) Open() bool { return a.Ended.IsZero() }

// Shown reports whether a person has something of it left to dismiss.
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
	// A row that does not parse must not read as one that names nobody.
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

// GetAllowance returns one permission, or ErrNotFound.
func (s *Store) GetAllowance(ctx context.Context, id string) (Allowance, error) {
	return getAllowance(dbCtx{ctx, s.db}, id)
}

// Allowances lists every permission, the newest first.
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

// HasOpenAllowance reports whether any permission is open, as recorded.
func (s *Store) HasOpenAllowance(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM allowances WHERE ended = 0`).Scan(&n)
	return n > 0, err
}

// AddAllowance stores a new permission, in one transaction, and ends an
// open one for the same room, or for a join from the same admin machine:
// a second permission replaces the first and never adds to it. The room
// must be held, and the networking decision in force must still be
// a.NetBase (ErrNetChanged), so that what is given is what was shown.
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

// ErrNetChanged: networking was decided again since the permission was
// shown to the person; nothing is stored.
var ErrNetChanged = errors.New("the networking decision changed")

// latestNetwork is the id of the networking decision in force, "" for none
// (LatestDecision, inside tx).
func latestNetwork(tx *sql.Tx) (string, error) {
	var id string
	err := tx.QueryRow(`SELECT id FROM requests WHERE kind = ? AND state = ? ORDER BY rowid DESC LIMIT 1`,
		RequestNetwork, RequestApproved).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// endAllowances ends the open permissions that where selects, inside tx.
func endAllowances(tx *sql.Tx, now time.Time, why, where string, args ...any) error {
	_, err := tx.Exec(`UPDATE allowances SET ended = ?, why = ?, rev = rev + 1 WHERE ended = 0 AND `+where,
		append([]any{ms(now), why}, args...)...)
	return err
}

// StopAllowances ends the permission id, or every open one when id is
// empty, and returns those it ended.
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

// DismissAllowance records that a person saw the record of permission id
// up to rev, as it was shown to them: something that happened since stays
// shown. ErrNotFound for an unknown id.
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

// SettleAllowances looks at every open permission at the time now, in one
// transaction: why, the rule (node.allowanceOver), says why one is over,
// "" while it is not. One that is over is ended; another has now noted as
// the latest time seen, at most once every allowanceSeenEvery. It returns
// those it ended.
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
		return nil
	})
	return ended, err
}

// allowanceSeenEvery is how stale the noted time may get before it is
// written again: well under the slack of the rule that judges a clock set
// back (node.AllowClockSlack), and no write every few seconds.
const allowanceSeenEvery = 30 * time.Second
