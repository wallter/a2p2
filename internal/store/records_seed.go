package store

// Seeding a machine: adding rooms, registering agents and their labels,
// and giving each its first cursors in the streams it starts from.

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// AddRoom is a test seam: a room with no log and no members, in which
// records of any author are held. Production makes rooms with CreateLogRoom
// and JoinLogRoom. It records a room this machine holds records for, if it is not
// already known (gen starts at 1), and starts every registered agent's
// reading in it at the room's current end (step 4 will start them at the
// admission frontier instead; see seedCursors).
func (s *Store) AddRoom(ctx context.Context, id, label, createID string, now time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO rooms (id, label, create_id, gen)
			VALUES (?,?,?,1) ON CONFLICT (id) DO NOTHING`, id, label, createID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		rows, err := tx.Query(`SELECT agent FROM registrations`)
		if err != nil {
			return err
		}
		var agents []string
		for rows.Next() {
			var a string
			if err := rows.Scan(&a); err != nil {
				rows.Close()
				return err
			}
			agents = append(agents, a)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, a := range agents {
			if err := seedCursors(tx, a, id, currentEnd); err != nil {
				return err
			}
		}
		return nil
	})
}

// Register records agent as registered, if it was not, and in the same
// transaction starts its reading at the current end of every stream of
// every room, so room-wide history from before it arrived is not unread
// for it (v0.2's behaviour). A message addressed to this agent (agent on
// node, this machine) is unread for it all the same if it is among the
// newest RegisterWindow records this machine holds (D73): in that
// message's stream the cursor starts just before the first such message,
// with Early there. It reports whether the agent is new.
func (s *Store) Register(ctx context.Context, node, agent string, now time.Time) (bool, error) {
	_, fresh, err := s.RegisterWith(ctx, node, Agent{Label: agent}, now, false, nil)
	return fresh, err
}

// RegisterWith registers a.Label. When a.ID is present, the same
// transaction saves the agent profile (keepRoute preserves the existing
// harness and directory for CLI refreshes). A label alone seeds only
// reading state. It returns the saved profile and whether the label is new.
//
// Registration leaves unseeded the streams of each room and
// author undecided returns, read in the same transaction: a head of the
// author's admission frontier is not held yet, so the agent's cursors
// there are seeded at that head when it arrives (Access.Frontier), as for
// an agent registered at the admission, not before it. The caller names
// only streams that seeding will reach (Machine.unadmitted: not those of
// a room set aside).
func (s *Store) RegisterWith(ctx context.Context, node string, a Agent, now time.Time, keepRoute bool, undecided func(*Reader) (map[[2]string]bool, error)) (Agent, bool, error) {
	agent := a.Label
	fresh := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if a.ID != "" {
			var err error
			a, err = touchAgent(tx, a, now, keepRoute)
			if err != nil {
				return err
			}
		}
		res, err := tx.Exec(`INSERT INTO registrations (agent) VALUES (?) ON CONFLICT DO NOTHING`, agent)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			// Only the profile changed. An open wait already has its
			// label and reads neither the directory nor activity times.
			stateOf(tx).inboxUnchanged = true
			return nil
		}
		fresh = true
		rows, err := tx.Query(`SELECT id FROM rooms WHERE gen > 0`)
		if err != nil {
			return err
		}
		var rooms []string
		for rows.Next() {
			var r string
			if err := rows.Scan(&r); err != nil {
				rows.Close()
				return err
			}
			rooms = append(rooms, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		var skip map[[2]string]bool
		if undecided != nil {
			if skip, err = undecided(&Reader{tx: tx}); err != nil {
				return err
			}
		}
		for _, r := range rooms {
			err := seedCursors(tx, agent, r, func(st Stream) int64 {
				if skip[[2]string{r, st.Author}] {
					return 0
				}
				return currentEnd(st)
			})
			if err != nil {
				return err
			}
		}
		return seedAddressed(tx, node, agent, s.regWindow())
	})
	if err != nil {
		return Agent{}, false, err
	}
	return a, fresh, nil
}

// RegisterWindow is how many of the newest records this machine holds a
// registration looks through for messages addressed to the new agent
// (D73). It bounds the work, and the time the one database connection
// is held, whatever the size of the history any member can grow: decoding
// a header takes a few microseconds, so 10,000 take tens of milliseconds.
// The same bound holds for the agent's first read, which walks from Early.
const RegisterWindow = 10000

// sqlNewestMessages reads the messages among the newest RegisterWindow
// records, in every room. A records row's rowid is the order this machine
// stored it in: rows are only inserted (place), never replaced, nothing
// here renumbers rowids (no VACUUM), and a stream's records are stored in
// position order, so in each stream
// the rows after a record's rowid are the positions after it. The range
// is a seek on the rowid (TestTheNewestRecordsAreReadBySeekingOnTheRowid);
// rows deleted with a room leave gaps, so it covers at most the window.
const sqlNewestMessages = `SELECT room, author, epoch, seq, hdr, sig FROM records
	WHERE rowid > (SELECT max(rowid) FROM records) - ? AND kind = ?`

// seedAddressedHook, set by a test, is told how many headers a
// registration decoded.
var seedAddressedHook func(decoded int)

// seedAddressed moves agent's cursors, just seeded by Register, back to
// just before the first message addressed to it among the newest
// RegisterWindow records held, stream by stream, and sets Early there
// (D73). A message's addressees are in its signed header, so no text
// is needed. In each stream Early is at least the position just before
// the oldest record of that stream the window covered, so the first read
// walks at most the window.
func (s *Store) regWindow() int {
	if s.registerWindow > 0 {
		return s.registerWindow
	}
	return RegisterWindow
}

func seedAddressed(tx *sql.Tx, node, agent string, window int) error {
	rows, err := tx.Query(sqlNewestMessages, window, string(core.KindMessage))
	if err != nil {
		return err
	}
	type key struct{ room, author, epoch string }
	first := map[key]int64{}
	want := core.Addressee{Node: node, Agent: agent}
	decoded := 0
	for rows.Next() {
		var k key
		var seq int64
		var hdr, sig []byte
		if err := rows.Scan(&k.room, &k.author, &k.epoch, &seq, &hdr, &sig); err != nil {
			rows.Close()
			return err
		}
		decoded++
		r, err := core.RecordFromParts(hdr, sig, nil)
		if err != nil {
			rows.Close()
			return fmt.Errorf("stored record does not parse: %w", err)
		}
		if !slices.Contains(r.Fields().To, want) {
			continue
		}
		if n, ok := first[k]; !ok || seq < n {
			first[k] = seq
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if seedAddressedHook != nil {
		seedAddressedHook(decoded)
	}
	for k, n := range first {
		// Only a cursor seeded just now moves: pos is still start, early
		// unset, and the message at or below start.
		if _, err := tx.Exec(`UPDATE cursors SET pos = ?, early = ? WHERE agent = ? AND room = ? AND author = ? AND epoch = ?
			AND pos = start AND early IS NULL AND start >= ?`, n-1, n-1, agent, k.room, k.author, k.epoch, n); err != nil {
			return err
		}
	}
	return nil
}

// currentEnd is where an agent registered now starts in a stream: after
// everything held.
func currentEnd(s Stream) int64 { return s.Contig }

// seedCursors starts agent's reading in room at frontier(stream) for every
// stream held, leaving existing cursors alone. This is the hook for the
// admission frontier of step 4: a machine admitted without history starts
// its agents at the admitter's positions, not at the current end.
func seedCursors(tx *sql.Tx, agent, room string, frontier func(Stream) int64) error {
	ss, err := (&Reader{tx: tx}).Streams(room)
	if err != nil {
		return err
	}
	for _, st := range ss {
		n := frontier(st)
		if n <= 0 {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO cursors (agent, room, author, epoch, start, pos) VALUES (?,?,?,?,?,?)
			ON CONFLICT DO NOTHING`, agent, room, st.Author, st.Epoch, n, n); err != nil {
			return err
		}
	}
	return nil
}
