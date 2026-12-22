package node

// SECURITY: signatures of peer data are checked here, before Rooms.mu and the write transaction. Only the result for one
// key is carried inside; admission, room, position, prev and forks are decided there, and another key is checked again.
import (
	"context"
	"encoding/json"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
)

type checkedRecord struct {
	rec *core.Record
	key *core.PublicKey
	v   *core.VerifiedRecord
}

func (c checkedRecord) verified(keys core.Keys) (*core.VerifiedRecord, bool) {
	if c.key == nil || !c.key.Equal(keys(c.rec.Author())) {
		v, err := c.rec.Verified(keys)
		return v, err == nil
	}
	return c.v, c.v != nil
}

type checkedPull struct {
	records []checkedRecord
	entries [][]byte

	refusedEntries int
	signed         map[string]bool
}

func (c checkedPull) refusedOf(res []EntryResult) int {
	n := c.refusedEntries
	for _, x := range res {
		keyWithheld := x.Reason == core.CodeUnknownKey && c.signed[x.ID]
		if x.Disposition == members.Invalid && !keyWithheld {
			n++
		}
	}
	return n
}

func (x *Exchange) check(ctx context.Context, room, peer string, entries, records []json.RawMessage) (checkedPull, error) {
	c := checkedPull{records: make([]checkedRecord, len(records)), signed: map[string]bool{}}
	if len(entries)+len(records) == 0 {
		return c, nil
	}
	for i, w := range records {
		c.records[i].rec, _ = core.ParseRecord(w)
	}
	parsed := make([]*core.Entry, len(entries))
	for i, w := range entries {
		parsed[i], _ = core.ParseEntry(w)
	}
	keys, createID, held := x.r.checkKeys(room, parsed)
	if !held {
		return c, ErrNoRoom
	}
	step := func() error {
		if err := x.r.m.hookAt("pull:check"); err != nil {
			return err
		}
		return ctx.Err()
	}
	for i, e := range parsed {
		if e == nil {
			c.refusedEntries++
			continue
		}
		if f := e.Fields(); f.Room == room && (f.Kind != core.EntryCreate || e.ID() == createID) {
			if err := step(); err != nil {
				return c, err
			}
			_, err := e.Verified(keys)
			if err != nil && core.RefusalCode(err) != core.CodeUnknownKey {
				c.refusedEntries++
				continue
			}
			c.signed[e.ID()] = err == nil
		}
		c.entries = append(c.entries, entries[i])
	}
	if _, member := x.r.memberOf(room, peer); !member {
		return c, nil
	}
	for i := range c.records {
		r := &c.records[i]
		if r.rec == nil || r.rec.Fields().Room != room {
			continue
		}
		key := keys(r.rec.Author())
		if key == nil {
			continue
		}
		if err := step(); err != nil {
			return c, err
		}
		r.key = key
		r.v, _ = r.rec.Verified(keys)
	}
	return c, nil
}

func (r *Rooms) checkKeys(room string, entries []*core.Entry) (keys core.Keys, createID string, held bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[room]
	if rl == nil {
		return nil, "", false
	}
	return r.keysOf(rl, entries...), rl.createID, true
}
