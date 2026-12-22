package node

// SECURITY: signatures of peer data are checked here, before Rooms.mu and the write transaction. Only the result for one
// key is carried inside; admission, room, position, prev and forks are decided there, and another key is checked again.
// Records of a machine that is not a member are not even parsed here. Those of a member whose own entries remove it are
// checked for nothing; the limits on its requests bound that.
import (
	"context"
	"encoding/json"

	"github.com/wallter/a2p2/internal/core"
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

func parseRecords(wires []json.RawMessage) []checkedRecord {
	out := make([]checkedRecord, len(wires))
	for i, w := range wires {
		out[i].rec, _ = core.ParseRecord(w)
	}
	return out
}

type checkedEntry struct {
	e   *core.Entry
	bad error

	key *core.PublicKey
	v   *core.VerifiedEntry
	err error
}

func entryKey(e *core.Entry, keys core.Keys) *core.PublicKey {
	if e.Fields().Kind == core.EntryCreate {
		return e.Key()
	}
	return keys(e.Author())
}

func (c checkedEntry) verified(keys core.Keys) (*core.VerifiedEntry, error) {
	if c.key == nil || !c.key.Equal(entryKey(c.e, keys)) {
		return c.e.Verified(keys)
	}
	return c.v, c.err
}

func parseEntries[W ~[]byte](wires []W) []checkedEntry {
	out := make([]checkedEntry, len(wires))
	for i, w := range wires {
		out[i].e, out[i].bad = core.ParseEntry(w)
	}
	return out
}

func parsedEntries(cs []checkedEntry) []*core.Entry {
	out := make([]*core.Entry, len(cs))
	for i, c := range cs {
		out[i] = c.e
	}
	return out
}

type checkedPull struct {
	entries []checkedEntry
	records []checkedRecord
	member  bool
}

func (c checkedPull) recordsOf(wires []json.RawMessage) []checkedRecord {
	if c.member {
		return c.records
	}
	return parseRecords(wires)
}

func (x *Exchange) check(ctx context.Context, room, peer string, entries, records []json.RawMessage) (checkedPull, error) {
	c := checkedPull{entries: parseEntries(entries)}
	if _, c.member = x.r.memberOf(room, peer); c.member {
		c.records = parseRecords(records)
	}
	if len(c.entries)+len(c.records) == 0 {
		return c, nil
	}
	keys, createID, held := x.r.checkKeys(room, parsedEntries(c.entries))
	if !held {
		return c, ErrNoRoom
	}
	step := func() error {
		if err := x.r.m.hookAt("pull:check"); err != nil {
			return err
		}
		return ctx.Err()
	}
	for i := range c.entries {
		e := &c.entries[i]
		if e.bad != nil || e.e.Fields().Room != room || e.e.Fields().Kind == core.EntryCreate && e.e.ID() != createID {
			continue
		}
		key := entryKey(e.e, keys)
		if key == nil {
			continue
		}
		if err := step(); err != nil {
			return c, err
		}
		e.key = key
		e.v, e.err = e.e.Verified(keys)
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
