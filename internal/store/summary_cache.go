// The runs of positions without text, kept in memory for each room and brought up
// to date at each commit.

package store

import (
	"database/sql"
	"sync"
)

type textCache struct {
	mu    sync.Mutex
	rooms map[string]roomText
	gen   map[string]uint64
	reset uint64
}

func (c *textCache) committed(ts *txState) {
	by := map[string][]textNote{}
	for _, n := range ts.notes {
		by[n.room] = append(by[n.room], n)
	}
	if c.gen == nil {
		c.gen = map[string]uint64{}
	}
	for room := range ts.drop {
		c.gen[room]++
		delete(c.rooms, room)
	}
	for room, ns := range by {
		c.gen[room]++
		if rt := c.rooms[room]; rt != nil {
			c.rooms[room] = rt.with(ns)
		}
	}
}

func (c *textCache) dropped() {
	c.rooms = nil
	c.reset++
}

func loadText(tx *sql.Tx, room string) (roomText, error) {
	rows, err := tx.Query(`SELECT author, epoch, seq, id, reason, created FROM records WHERE room = ? AND reason != 'live'`, room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ns []textNote
	for rows.Next() {
		n := textNote{room: room}
		if err := rows.Scan(&n.author, &n.epoch, &n.seq, &n.id, &n.reason, &n.created); err != nil {
			return nil, err
		}
		ns = append(ns, n)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return roomText{}.with(ns), nil
}

func (rd *Reader) roomTextFor(ts *txState, room string) (roomText, error) {
	var mine []textNote
	if ts.write {
		if ts.drop[room] {
			return nil, nil
		}
		for _, n := range ts.notes {
			if n.room == room {
				mine = append(mine, n)
			}
		}
	}
	c := &ts.s.texts
	c.mu.Lock()
	rt := c.rooms[room]
	gen, reset := c.gen[room], c.reset
	c.mu.Unlock()
	if rt == nil {
		var err error
		if rt, err = loadText(rd.tx, room); err != nil {
			return nil, err
		}
		if ts.s.summaryHook != nil {
			ts.s.summaryHook("summary:loaded")
		}
		if len(mine) > 0 {
			return rt, nil
		}

		c.mu.Lock()
		switch {
		case c.gen[room] != gen || c.reset != reset:
		case c.rooms[room] != nil:
			rt = c.rooms[room]
		default:
			if c.rooms == nil {
				c.rooms = map[string]roomText{}
			}
			c.rooms[room] = rt
		}
		c.mu.Unlock()
	}
	if len(mine) == 0 {
		return rt, nil
	}
	return rt.with(mine), nil
}
