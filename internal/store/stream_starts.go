package store

import (
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/wallter/a2p2/internal/core"
)

// StreamStart is what readers need of the first record of a stream.
type StreamStart struct {
	ID      string
	Created time.Time
	Links   []StreamPos // the streams that this one goes on from
}

type StreamPos struct {
	Epoch string
	Seq   int64
}

// startsMax bounds the links kept in memory, in bytes. A usual stream, with one
// link, takes about 250.
const startsMax = 8 << 20

// startSize is what an entry of the map takes beside its strings and links, estimated.
const startSize = 100

// streamStarts keeps the links of first records. A stream begins with each daemon
// start of its author, and every view of a room needs them all. The id is the hash
// of the header that holds the links, so what is kept can never be out of date.
type streamStarts struct {
	mu   sync.Mutex
	m    map[string][]StreamPos
	size int
}

func sizeOfStart(id string, links []StreamPos) int {
	n := startSize + len(id) + cap(links)*int(unsafe.Sizeof(StreamPos{}))
	for _, l := range links {
		n += len(l.Epoch)
	}
	return n
}

func (c *streamStarts) get(id string) ([]StreamPos, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	links, ok := c.m[id]
	return links, ok
}

func (c *streamStarts) put(id string, links []StreamPos) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string][]StreamPos{}
	}
	n := sizeOfStart(id, links)
	if _, ok := c.m[id]; ok || n > startsMax {
		return
	}
	for old, had := range c.m {
		if c.size+n <= startsMax {
			break
		}
		c.size -= sizeOfStart(old, had)
		delete(c.m, old)
	}
	c.m[id] = links
	c.size += n
}

const sqlStreams = `SELECT s.author, s.epoch, s.contig, s.known, s.known_at, coalesce(r.id, ''), coalesce(r.created, 0)
	FROM streams s LEFT JOIN records r ON r.room = s.room AND r.author = s.author AND r.epoch = s.epoch AND r.seq = 1
	WHERE s.room = ? ORDER BY s.author, s.epoch`

func (rd *Reader) Streams(room string) ([]Stream, error) {
	out, err := rd.streamRows(room)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if st := out[i].First; st != nil {
			if st.Links, err = rd.startLinks(room, st.ID); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func (rd *Reader) streamRows(room string) ([]Stream, error) {
	rows, err := rd.tx.Query(sqlStreams, room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Stream
	for rows.Next() {
		var s Stream
		var knownAt, created int64
		var first string
		if err := rows.Scan(&s.Author, &s.Epoch, &s.Contig, &s.Known, &knownAt, &first, &created); err != nil {
			return nil, err
		}
		if first != "" {
			s.First = &StreamStart{ID: first, Created: fromMS(created)}
		}
		if knownAt != 0 {
			s.KnownAt = fromMS(knownAt)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// RoomSize changes with every new record and log entry of a room, and when
// pruning ends texts there.
type RoomSize struct{ Records, Entries, Ended int64 }

func (rd *Reader) RoomSize(room string) (z RoomSize, err error) {
	err = rd.tx.QueryRow(`SELECT (SELECT coalesce(sum(contig), 0) FROM streams WHERE room = ?1),
		coalesce((SELECT arrivals FROM rooms WHERE id = ?1), 0)`, room).Scan(&z.Records, &z.Entries)
	z.Ended = stateOf(rd.tx).s.reading.slot(textsEnded, room).Load()
	return z, err
}

func (rd *Reader) startLinks(room, id string) ([]StreamPos, error) {
	ts := stateOf(rd.tx)
	if ts != nil {
		if links, ok := ts.s.starts.get(id); ok {
			return links, nil
		}
	}
	var hdr sql.RawBytes
	var sigLen int
	rows, err := rd.tx.Query(`SELECT hdr, octet_length(sig) FROM records WHERE room = ? AND id = ?`, room, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var links []StreamPos
	for rows.Next() {
		if err := rows.Scan(&hdr, &sigLen); err != nil {
			return nil, err
		}
		var d core.StoredRecordDecoder
		f, _, _, err := d.Decode(hdr, sigLen, nil)
		if err != nil {
			return nil, fmt.Errorf("stored record does not parse: %w", err)
		}
		rd.read++
		for _, l := range f.Links {
			links = append(links, StreamPos{strings.Clone(l.Epoch), l.Seq}) // not the header that it may be a part of
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if ts != nil {
		ts.s.starts.put(id, links)
	}
	return links, nil
}
