// Who may see and write on this computer from elsewhere (Remote Control, D230).

package store

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"slices"
	"time"
)

// The kinds of a grant: for another computer, named by its full id, and for a
// device that signs in at the door, named by the hash of its secret.
const (
	GrantComputer = "computer"
	GrantDevice   = "device"
)

// Where a grant came from.
const (
	GrantByTerminal = "terminal"
	GrantByConfig   = "config"
)

// Reasons for the end of a grant, beside EndedTime, EndedStopped and EndedReplaced.
const (
	EndedNotInConfig  = "its entry in config.json is gone"
	EndedNoSharedRoom = "it shares no room with this computer any more"
	EndedUnused       = "it was not used for 30 days"
	EndedSignedOut    = "it signed itself out"
)

// Grant is what one computer or device may do here until a date. At most one is
// open for each. An ended row stays: it is how a stopped entry of the
// configuration file stays stopped.
type Grant struct {
	ID, Kind, Who string
	Name          string // of a device: its browser and address, as it signed in
	May           string // remote.JoinRights
	Origin        string

	Created, Until time.Time
	Used           time.Time // the last use the log has
	Ended          time.Time
	Why            string

	Rev, Dismissed int64
}

func (g Grant) Open() bool { return g.Ended.IsZero() }

// Shown reports whether something changed since the person dismissed it.
func (g Grant) Shown() bool { return g.Rev > g.Dismissed }

const grantCols = `id, kind, who, name, may, origin, created, until, used, ended, why, rev, dismissed`

func scanGrant(rows *sql.Rows) (Grant, error) {
	var g Grant
	var created, until, used, ended int64
	err := rows.Scan(&g.ID, &g.Kind, &g.Who, &g.Name, &g.May, &g.Origin, &created, &until, &used, &ended, &g.Why, &g.Rev, &g.Dismissed)
	g.Created, g.Until = fromMS(created), fromMS(until)
	if used != 0 {
		g.Used = fromMS(used)
	}
	if ended != 0 {
		g.Ended = fromMS(ended)
	}
	return g, err
}

func grantsWhere(tx *sql.Tx, where string, args ...any) ([]Grant, error) {
	return queryAll(tx, `SELECT `+grantCols+` FROM grants `+where+` ORDER BY rowid DESC`, scanGrant, args...)
}

// Grants lists every grant, the newest first.
func (s *Store) Grants(ctx context.Context) ([]Grant, error) {
	return queryAllCtx(ctx, s.db, `SELECT `+grantCols+` FROM grants ORDER BY rowid DESC`, scanGrant)
}

// OpenGrants lists the grants that have not ended.
func (s *Store) OpenGrants(ctx context.Context) ([]Grant, error) {
	return queryAllCtx(ctx, s.db, `SELECT `+grantCols+` FROM grants WHERE ended = 0 ORDER BY rowid DESC`, scanGrant)
}

func addGrant(tx *sql.Tx, g Grant) error {
	if err := endGrants(tx, g.Created, EndedReplaced, `kind = ? AND who = ?`, g.Kind, g.Who); err != nil {
		return err
	}
	_, err := tx.Exec(`INSERT INTO grants (id, kind, who, name, may, origin, created, until) VALUES (?,?,?,?,?,?,?,?)`,
		g.ID, g.Kind, g.Who, g.Name, g.May, g.Origin, ms(g.Created), ms(g.Until))
	return err
}

const endGrantSQL = `UPDATE grants SET ended = ?, why = ?, rev = rev + 1,
		dismissed = CASE WHEN ? THEN rev + 1 ELSE dismissed END WHERE ended = 0 AND `

func endGrants(tx *sql.Tx, now time.Time, why, where string, args ...any) error {
	_, err := tx.Exec(endGrantSQL+where,
		append([]any{ms(now), why, byPerson(why)}, args...)...)
	return err
}

// grantTx is a transaction that no inbox shows.
func (s *Store) grantTx(ctx context.Context, fn func(*sql.Tx) error) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		stateOf(tx).inboxUnchanged = true
		return fn(tx)
	})
}

// BindLocalNode supplies the local key's ID for membership checks, including
// the ones made while replaying the room logs at startup.
func (s *Store) BindLocalNode(id string) {
	if id == "" {
		panic("store: empty local machine ID")
	}
	if !s.localNode.CompareAndSwap(nil, &id) && *s.localNode.Load() != id {
		panic("store: two machine identities for one open store")
	}
}

// endUnshared ends the grants given at a terminal to computers that share no
// room any more. It runs in the transaction that takes the membership away, so
// that a computer which is admitted again finds no old grant. An entry of the
// configuration file stays: it counts while a room is shared.
func endUnshared(tx *sql.Tx, now time.Time) error {
	ts := stateOf(tx)
	self := ts.s.localNode.Load()
	if self == nil {
		// Standalone store users need no identity until a terminal grant
		// depends on membership. Never interpret a missing ID as a removal.
		var needed bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM grants WHERE ended = 0 AND kind = ? AND origin = ?)`,
			GrantComputer, GrantByTerminal).Scan(&needed); err != nil {
			return err
		}
		if needed {
			return errors.New("store: checking shared rooms for remote control needs the local machine ID")
		}
		return nil
	}
	ended, err := queryAll(tx, endGrantSQL+`kind = ? AND origin = ? AND
		NOT EXISTS (SELECT 1 FROM room_members peer JOIN room_members self ON self.room = peer.room
			WHERE peer.node = grants.who AND peer.member = 1 AND self.node = ? AND self.member = 1)
		RETURNING `+grantCols, scanGrant, ms(now), EndedNoSharedRoom, byPerson(EndedNoSharedRoom),
		GrantComputer, GrantByTerminal, *self)
	if err == nil {
		ts.lostGrants = append(ts.lostGrants, ended...)
	}
	return err
}

// Only computer grants can end with a room. Never log a device credential.
func (ts *txState) logLostGrants() {
	for _, g := range ts.lostGrants {
		slog.Warn("remote control: a computer grant ended", "id", g.ID, "computer", g.Who, "why", g.Why)
	}
}

// AddGrant stores g in the place of the open grant of the same computer. A
// computer that lost the last shared room meanwhile gets none.
func (s *Store) AddGrant(ctx context.Context, g Grant) error {
	return s.grantTx(ctx, func(tx *sql.Tx) error {
		if err := addGrant(tx, g); err != nil {
			return err
		}
		if err := endUnshared(tx, g.Created); err != nil {
			return err
		}
		var open bool
		if err := tx.QueryRow(`SELECT ended = 0 FROM grants WHERE id = ?`, g.ID).Scan(&open); err != nil || open {
			return err
		}
		return errors.New(EndedNoSharedRoom)
	})
}

// ConfigGrants makes the open grants of the configuration file those of
// entries. An entry counts once: one that a person stopped, that ran out or
// that another grant replaced gives nothing again, however often it is read.
// Only one that ended because it was taken out of the file does.
func (s *Store) ConfigGrants(ctx context.Context, entries []Grant, now time.Time) error {
	return s.grantTx(ctx, func(tx *sql.Tx) error {
		held, err := grantsWhere(tx, `WHERE origin = ?`, GrantByConfig)
		if err != nil {
			return err
		}
		same := func(a, b Grant) bool {
			return a.Kind == b.Kind && a.Who == b.Who && a.May == b.May && a.Until.Equal(b.Until)
		}
		for _, g := range held {
			if g.Open() && !slices.ContainsFunc(entries, func(e Grant) bool { return same(e, g) }) {
				if err := endGrants(tx, now, EndedNotInConfig, `id = ?`, g.ID); err != nil {
					return err
				}
			}
		}
		for _, e := range entries {
			counted := slices.ContainsFunc(held, func(g Grant) bool { return same(e, g) && g.Why != EndedNotInConfig })
			if counted || !now.Before(e.Until) {
				continue
			}
			if err := addGrant(tx, e); err != nil {
				return err
			}
		}
		return nil
	})
}

// SettleGrants ends each open grant for which why gives a reason. It writes
// nothing if there is none.
func (s *Store) SettleGrants(ctx context.Context, now time.Time, why func(Grant) string) (ended []Grant, err error) {
	err = s.grantTx(ctx, func(tx *sql.Tx) error {
		open, err := grantsWhere(tx, `WHERE ended = 0`)
		if err != nil {
			return err
		}
		for _, g := range open {
			w := why(g)
			if w == "" {
				continue
			}
			if err := endGrants(tx, now, w, `id = ?`, g.ID); err != nil {
				return err
			}
			g.Ended, g.Why, g.Rev = now, w, g.Rev+1
			if byPerson(w) {
				g.Dismissed = g.Rev
			}
			ended = append(ended, g)
		}
		stateOf(tx).nothing = len(ended) == 0
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ended, nil
}

// StopGrants ends the open grant id, or every open one if id is empty.
func (s *Store) StopGrants(ctx context.Context, id string, now time.Time) ([]Grant, error) {
	return s.SettleGrants(ctx, now, func(g Grant) string {
		if id == "" || g.ID == id {
			return EndedStopped
		}
		return ""
	})
}

func (s *Store) DismissGrant(ctx context.Context, id string, rev int64) error {
	return s.grantTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE grants SET dismissed = max(dismissed, min(?, rev)) WHERE id = ?`, rev, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
		return nil
	})
}

// RemoteLine is one line of the log of Remote Control. It holds no text of a
// message.
type RemoteLine struct {
	At     time.Time
	Who    string // the full id of the computer that asked, or the id of the device's grant
	Op     string
	About  string // a room's id or the agents written to; empty if it was about neither
	Result string
}

// remoteLogKeep is how many lines the log holds. The oldest go first.
const remoteLogKeep = 2000

// NoteRemote adds a line, and with used the time of the last use of the open
// grant of that computer or device.
func (s *Store) NoteRemote(ctx context.Context, l RemoteLine, used bool) error {
	return s.grantTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO remote_log (at, who, op, about, result) VALUES (?,?,?,?,?)`,
			ms(l.At), l.Who, l.Op, l.About, l.Result); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM remote_log WHERE rowid <= (SELECT max(rowid) FROM remote_log) - ?`, remoteLogKeep); err != nil || !used {
			return err
		}
		_, err := tx.Exec(`UPDATE grants SET used = max(used, ?) WHERE ended = 0 AND (kind = ? AND who = ? OR id = ?)`, ms(l.At), GrantComputer, l.Who, l.Who)
		return err
	})
}

// RemoteLog lists the lines of the log, the newest first.
func (s *Store) RemoteLog(ctx context.Context) ([]RemoteLine, error) {
	return queryAllCtx(ctx, s.db, `SELECT at, who, op, about, result FROM remote_log ORDER BY rowid DESC`,
		func(rows *sql.Rows) (l RemoteLine, err error) {
			var at int64
			err = rows.Scan(&at, &l.Who, &l.Op, &l.About, &l.Result)
			l.At = fromMS(at)
			return l, err
		})
}
