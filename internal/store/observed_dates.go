// When each peer last reported what. An idle peer says the same at every round,
// and only the date moves: such dates stay in memory and are written together
// every few minutes, so that the disk of an idle machine can rest.

package store

import (
	"context"
	"database/sql"
	"maps"
	"sync"
	"time"
)

// datesKept is how old the dates on the disk may get while reports go on. Only a
// crash loses the newer ones: Close writes them.
const datesKept = 5 * time.Minute

type obsKey struct{ room, peer, author string }

// observedDates are the dates of rows of observed that are newer than on the disk.
type observedDates struct {
	mu      sync.Mutex
	at      map[obsKey]int64
	written time.Time // when all were written last
}

// dateChanges is what a transaction does to the dates once it is committed.
type dateChanges struct {
	same    map[obsKey]int64 // reported again without a change
	written map[obsKey]int64
	gone    []obsKey // rows written in full, or deleted; without a peer all of the room
	all     time.Time
}

// allOf in the place of an author means every row of the peer.
const allOf = "\x00"

func (g obsKey) forget(dates map[obsKey]int64) {
	if g.peer != "" && g.author != allOf {
		delete(dates, g)
		return
	}
	maps.DeleteFunc(dates, func(k obsKey, _ int64) bool { return k.room == g.room && (g.peer == "" || k.peer == g.peer) })
}

// drop is for rows that the transaction writes in full or deletes.
func (c *dateChanges) drop(g obsKey) {
	c.gone = append(c.gone, g)
	g.forget(c.same)
}

func (d *observedDates) commit(c *dateChanges) {
	if c.same == nil && c.gone == nil && c.all.IsZero() && c.written == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for k, at := range c.written {
		if d.at[k] <= at { // else a newer one came since
			delete(d.at, k)
		}
	}
	for _, g := range c.gone {
		g.forget(d.at)
	}
	if d.at == nil {
		d.at = map[obsKey]int64{}
	}
	maps.Copy(d.at, c.same)
	if !c.all.IsZero() {
		d.written = c.all
	}
}

// due reports whether the dates are to be written. A clock that was set back makes them due.
func (d *observedDates) due(now time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	age := now.Sub(d.written)
	return age >= datesKept || age <= -datesKept
}

func (d *observedDates) of(k obsKey, stored int64) time.Time {
	d.mu.Lock()
	defer d.mu.Unlock()
	if at, ok := d.at[k]; ok {
		return fromMS(at)
	}
	return fromMS(stored)
}

// newest puts into dates what is newer here, by the name that of gives a key.
func (d *observedDates) newest(dates map[string]time.Time, of func(obsKey) (name string, ok bool)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for k, at := range d.at {
		if name, ok := of(k); ok && fromMS(at).After(dates[name]) {
			dates[name] = fromMS(at)
		}
	}
}

// write stores all dates, those of the transaction itself too.
func (d *observedDates) write(tx *sql.Tx, c *dateChanges) error {
	d.mu.Lock()
	c.written = maps.Clone(d.at)
	d.mu.Unlock()
	if c.written == nil {
		c.written = map[obsKey]int64{}
	}
	for _, g := range c.gone { // written in full or deleted by this transaction
		g.forget(c.written)
	}
	maps.Copy(c.written, c.same)
	c.same = nil
	for k, at := range c.written {
		if _, err := tx.Exec(`UPDATE observed SET at = ? WHERE room = ? AND peer = ? AND author = ?`, at, k.room, k.peer, k.author); err != nil {
			return err
		}
	}
	return nil
}

// putObserved stores a row of a report, or only its date if the row says the same.
func (t *Tx) putObserved(k obsKey, digest string, detail any, at time.Time) error {
	res, err := t.read.Exec(`INSERT INTO observed (room, peer, author, digest, detail, at) VALUES (?,?,?,?,?,?)
		ON CONFLICT (room, peer, author) DO UPDATE SET digest = excluded.digest, detail = excluded.detail, at = excluded.at
		WHERE digest <> excluded.digest OR detail IS NOT excluded.detail`, k.room, k.peer, k.author, digest, detail, ms(at))
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	c := &t.state.dates
	if n > 0 { // the date too
		c.drop(k)
	} else {
		if c.same == nil {
			c.same = map[obsKey]int64{}
		}
		c.same[k] = ms(at)
	}
	return err
}

// heardAt is the date of a row of observed that has the date stored on the disk.
func (t *Tx) heardAt(k obsKey, stored int64) int64 {
	if at, ok := t.state.dates.same[k]; ok {
		return at
	}
	return max(stored, ms(t.state.s.dates.of(k, stored)))
}

// writeDates writes the dates of all rows if it is time to.
func (t *Tx) writeDates(now time.Time) error {
	d := &t.state.s.dates
	if !d.due(now) {
		return nil
	}
	t.state.dates.all = now
	return d.write(t.read, &t.state.dates)
}

// WriteDates writes the dates that only memory holds, as Close does: for a copy
// of the file that is to have them.
func (s *Store) WriteDates(ctx context.Context) error {
	s.dates.mu.Lock()
	n := len(s.dates.at)
	s.dates.mu.Unlock()
	if n == 0 {
		return nil
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		stateOf(tx).inboxUnchanged = true
		return s.dates.write(tx, &stateOf(tx).dates)
	})
}
