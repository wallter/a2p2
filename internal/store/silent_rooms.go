// Which rooms hold nothing for an agent, asked for all rooms at once.

package store

import (
	"database/sql"
	"fmt"
	"sync"
)

// roomStreams is what the question needs to know of a room, the same for every agent.
type roomStreams struct {
	self    string
	version int64 // of the slot streamsSlot when it was read
	total   int64 // the sum of the stream lengths
	newest  int64 // the rowid of the newest record
	open    bool  // a stream has a gap, or an author whose mail is hidden
}

// roomsKeptMax bounds what is kept, also of rooms that this machine has left.
const roomsKeptMax = 4096

type roomsKept struct {
	mu sync.Mutex
	m  map[string]roomStreams
	// check reads each room again and stops the program if what was kept is out
	// of date: for tests, which so find a write that does not call streamsChanged.
	check bool
}

// streamsSlot is the slot of a room, no agent's, for its streams and members.
const streamsSlot = "\x01"

// streamsChanged must be called in every transaction that writes streams or
// room_members.
func streamsChanged(tx *sql.Tx, room string) { readingChanged(tx, streamsSlot, room) }

const sqlRoomStreams = `SELECT coalesce(sum(s.contig), 0), coalesce(max(l.rowid), 0),
	coalesce(max(s.known > s.contig OR (s.author <> ?2 AND NOT EXISTS (
		SELECT 1 FROM room_members m WHERE m.room = s.room AND m.node = s.author AND m.admitted = 1))), 0)
	FROM streams s LEFT JOIN records l ON l.room = s.room AND l.author = s.author AND l.epoch = s.epoch AND l.seq = s.contig
	WHERE s.room = ?1`

func (rd *Reader) readRoomStreams(room, self string) (r roomStreams, err error) {
	r.self, r.version = self, rd.ReadingVersion(streamsSlot, room)
	err = rd.tx.Stmt(stateOf(rd.tx).s.roomStreams).QueryRow(room, self).Scan(&r.total, &r.newest, &r.open)
	return r, err
}

func (rd *Reader) roomStreams(room, self string) (roomStreams, error) {
	ts := stateOf(rd.tx)
	if ts.write { // what is read here may yet be undone
		return rd.readRoomStreams(room, self)
	}
	k := &ts.s.rooms
	k.mu.Lock()
	kept, ok := k.m[room]
	k.mu.Unlock()
	ok = ok && kept.self == self && kept.version == rd.ReadingVersion(streamsSlot, room)
	if ok && !k.check {
		return kept, nil
	}
	r, err := rd.readRoomStreams(room, self)
	if err != nil {
		return r, err
	}
	if ok && r != kept {
		panic(fmt.Sprintf("store: streams of %s kept as %+v are %+v: a write did not call streamsChanged", room, kept, r))
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.m == nil {
		k.m = map[string]roomStreams{}
	}
	if _, held := k.m[room]; !held && len(k.m) >= roomsKeptMax {
		for old := range k.m {
			delete(k.m, old)
			break
		}
	}
	k.m[room] = r
	return r, nil
}

const sqlAgentRows = `SELECT c.room, c.author = '', c.pos, coalesce(s.contig, 0) FROM cursors c
	LEFT JOIN streams s ON s.room = c.room AND s.author = c.author AND s.epoch = c.epoch
	WHERE c.agent = ?1 AND c.room BETWEEN ?2 AND ?3`

// SilentRooms returns, of the given rooms, those whose streams can hold nothing
// for the agent, with its level there. silentAt is the sum of the stream lengths
// up to which the caller knows that a room holds nothing for it, or -1.
func (rd *Reader) SilentRooms(agent, self string, rooms []string, silentAt func(room string) int64) (map[string]string, error) {
	m, registered, err := rd.marks(agent, "")
	if err != nil {
		return nil, err
	}
	if !registered {
		return nil, ErrNotFound
	}
	from, to := "", "\U0010ffff"
	if len(rooms) == 1 {
		from, to = rooms[0], rooms[0]
	}
	type agentRoom struct {
		mark   int64
		behind bool // a row of its own says that it has not read a stream to its end
	}
	of := map[string]agentRoom{}
	rows, err := rd.tx.Query(sqlAgentRows, agent, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var room string
		var isMark bool
		var pos, contig int64
		if err := rows.Scan(&room, &isMark, &pos, &contig); err != nil {
			return nil, err
		}
		a := of[room]
		if isMark {
			a.mark = pos
		} else {
			a.behind = a.behind || pos < contig
		}
		of[room] = a
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	levels, def, err := rd.levelsOf(agent)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rooms))
	for _, room := range rooms {
		r, err := rd.roomStreams(room, self)
		if err != nil {
			return nil, err
		}
		a := of[room]
		read := !a.behind && r.newest <= max(a.mark, m.since)
		if r.open || !read && silentAt(room) != r.total {
			continue
		}
		out[room] = def
		if l, ok := levels[room]; ok {
			out[room] = l
		}
	}
	return out, nil
}

// levelsOf returns the agent's level in each room where it has its own, and its default.
func (rd *Reader) levelsOf(agent string) (levels map[string]string, def string, err error) {
	rows, err := rd.tx.Query(`SELECT room, level FROM levels WHERE agent = ?`, agent)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	levels, def = map[string]string{}, LevelAll
	for rows.Next() {
		var room, level string
		if err := rows.Scan(&room, &level); err != nil {
			return nil, "", err
		}
		if room == DefaultLevelRoom {
			def = level
		} else {
			levels[room] = level
		}
	}
	return levels, def, rows.Err()
}
