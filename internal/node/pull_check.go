package node

// SECURITY: signatures of peer data are checked here, before Rooms.mu and the write transaction. Only the result for one
// key is carried inside; admission, room, position, prev and forks are decided there, and another key is checked again.
// Records of a machine that is not a member are not even parsed here. Those of a member whose own entries remove it are
// checked for nothing; the limits on its requests bound that.
import (
	"context"
	"encoding/json"
	"sync"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

// pageRecords is the answer's page, parsed at the first call.
func pageRecords(r *wire.PullResponse) []checkedRecord {
	p, ok := r.Parsed.([]checkedRecord)
	if !ok {
		p = parseRecords(r.Page)
		r.Parsed = p
	}
	return p
}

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
	records func() []checkedRecord
}

// check checks the signatures of what the peer sent. It calls records, which
// parses them, only for a member; the caller of the result may do so later.
func (x *Exchange) check(ctx context.Context, room, peer string, entries []json.RawMessage, records func() []checkedRecord) (checkedPull, error) {
	c := checkedPull{entries: parseEntries(entries), records: sync.OnceValue(records)}
	var recs []checkedRecord
	if _, member := x.r.memberOf(room, peer); member {
		recs = c.records()
	}
	if len(c.entries)+len(recs) == 0 {
		return c, nil
	}
	keys, createID, held := x.r.checkKeys(room, parsedEntries(c.entries))
	if !held {
		return c, ErrNoRoom
	}
	var jobs []func()
	for i := range c.entries {
		e := &c.entries[i]
		if e.bad != nil || e.e.Fields().Room != room || e.e.Fields().Kind == core.EntryCreate && e.e.ID() != createID {
			continue
		}
		if e.key = entryKey(e.e, keys); e.key != nil {
			jobs = append(jobs, func() { e.v, e.err = e.e.Verified(only(e.key)) })
		}
	}
	for i := range recs {
		r := &recs[i]
		if r.rec == nil || r.rec.Fields().Room != room {
			continue
		}
		if r.key = keys(r.rec.Author()); r.key != nil {
			jobs = append(jobs, func() { r.v, _ = r.rec.Verified(only(r.key)) })
		}
	}
	return c, x.helpers.run(peer, jobs, func() error {
		if err := x.r.m.hookAt("pull:check"); err != nil {
			return err
		}
		return ctx.Err()
	})
}

func only(k *core.PublicKey) core.Keys { return func(string) *core.PublicKey { return k } }

func (r *Rooms) checkKeys(room string, entries []*core.Entry) (keys core.Keys, createID string, held bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[room]
	if rl == nil {
		return nil, "", false
	}
	return r.keysOf(rl, entries...), rl.createID, true
}
