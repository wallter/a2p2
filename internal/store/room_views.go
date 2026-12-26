// Which rooms' messages may look different after a transaction, for a page that
// shows one of them.

package store

import (
	"context"
	"database/sql"
	"hash/crc32"
	"sync/atomic"
	"time"
)

// roomViews holds the number of the last change of each room, hashed to a slot: a
// collision only makes a page load too much.
type roomViews struct {
	every atomic.Int64
	rooms [1024]atomic.Int64
}

func (v *roomViews) slot(room string) *atomic.Int64 {
	return &v.rooms[crc32.ChecksumIEEE([]byte(room))%uint32(len(v.rooms))]
}

// noRoom is for changesOnly: no message looks different.
const noRoom = ""

// changesOnly says that a transaction changes how messages look in this room at
// most. One that says nothing may have changed every room.
func changesOnly(tx *sql.Tx, room string) { stateOf(tx).view = &room }

func (v *roomViews) changed(ts *txState, version int64) {
	switch {
	case ts.view == nil:
		v.every.Store(version)
	case *ts.view != noRoom:
		v.slot(*ts.view).Store(version)
	}
}

// RoomVersion is another number after anything that may change how the messages
// of the room look, except time (ExpiredCreations) and the start of the daemon.
func (s *Store) RoomVersion(room string) int64 {
	return max(s.views.every.Load(), s.views.slot(room).Load())
}

// sqlExpiredCreations groups by +room, so that SQLite takes the few rows from the
// index on created and does not walk all records in the order of the rooms.
const sqlExpiredCreations = `SELECT room, MAX(created) FROM records
	WHERE ` + expiryCandidates + ` AND created <= ? GROUP BY +room`

// ExpiredCreations gives, for each room with texts that are past their time and
// not yet removed, when the newest of them was written.
func (s *Store) ExpiredCreations(ctx context.Context, now time.Time) (map[string]int64, error) {
	type row struct {
		room string
		at   int64
	}
	rows, err := queryAllCtx(ctx, s.db, sqlExpiredCreations,
		func(rows *sql.Rows) (r row, err error) { return r, rows.Scan(&r.room, &r.at) }, ms(now.Add(-Retention)))
	out := map[string]int64{}
	for _, r := range rows {
		out[r.room] = r.at
	}
	return out, err
}
