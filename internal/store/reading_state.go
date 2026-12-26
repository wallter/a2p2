// A counter for each agent and room of how often the agent's reading state
// there changed: what it was shown and confirmed, its level, skips and cursors.

package store

import (
	"database/sql"
	"hash/crc32"
	"sync/atomic"
)

// readingState hashes agent and room to a slot: a collision only makes a
// reader forget too much.
type readingState [4096]atomic.Int64

func (r *readingState) slot(agent, room string) *atomic.Int64 {
	return &r[crc32.ChecksumIEEE([]byte(agent+"\x00"+room))%uint32(len(r))]
}

const everyAgent = ""

// textsEnded is the slot of a room, no agent's, that counts the pruning passes
// that ended texts there.
const textsEnded = "\x00"

// readingChanged must be called in every transaction that writes reads, shown,
// skips, levels or cursors, or changes which text of the room is readable. It
// takes effect before the commit: no read runs meanwhile, as the database has
// one connection.
func readingChanged(tx *sql.Tx, agent, room string) {
	stateOf(tx).s.reading.slot(agent, room).Add(1)
}

// ReadingVersion changes whenever the agent's reading state in the room does.
func (rd *Reader) ReadingVersion(agent, room string) int64 {
	return stateOf(rd.tx).s.reading.version(agent, room)
}

func (r *readingState) version(agent, room string) int64 {
	return r.slot(agent, room).Load() + r.slot(everyAgent, room).Load()
}

// MailVersion is another number after every write that may change what the agent
// reads in the room. Asked for before the room is read, it says of that reading
// whether it still holds, but for texts that end with time.
func (s *Store) MailVersion(agent, room string) int64 {
	return s.RoomVersion(room) + s.reading.version(agent, room) // each only grows
}
