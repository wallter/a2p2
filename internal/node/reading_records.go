// The records of one view, read from the store when asked for and then kept: by
// id, by position and by what refers to them.

package node

import (
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func (v *roomView) keep(h store.Held) *rec {
	return v.cache(store.ReadRecord{ID: h.Record.ID(), Author: h.Record.Author(), Fields: h.Record.Fields(), Reason: h.Reason, Effect: h.Effect}, h.Record)
}

func (v *roomView) cacheMessage(h store.ReadRecord, referenced bool) *rec {
	x := v.cache(h, nil)
	if !referenced {
		v.byRef[x.id] = nil
	}
	return x
}

func (v *roomView) cache(h store.ReadRecord, wire *core.Record) *rec {
	if v.keepHook != nil {
		v.keepHook()
	}
	if r := v.byID[h.ID]; r != nil {
		if wire != nil {
			r.wire = wire
		}
		return r
	}
	r := &rec{wire: wire, effect: h.Effect, f: h.Fields, id: h.ID, author: h.Author, reason: h.Reason}
	if r.reason == store.ReasonLive || r.reason == store.ReasonMissing && !v.undecidedAuthor(r.author) {
		if store.TextExpired(r.f.Created, v.now) {
			r.late = r.reason == store.ReasonMissing
			r.reason = store.ReasonExpired
			v.expiry.clockOnly = true
		} else {
			v.expiry.merge(inboxExpiry{next: r.f.Created.Add(store.Retention)})
		}
	}
	v.byID[r.id] = r
	k := r.stream()
	if v.byPos[k] == nil {
		v.byPos[k] = map[int64]*rec{}
	}
	v.byPos[k][r.f.Seq] = r
	return r
}

func (v *roomView) get(id string) (*rec, error) {
	if id == "" || v.absent[id] {
		return nil, nil
	}
	if r := v.byID[id]; r != nil {
		if v.hidden(r.author) {
			return nil, nil
		}
		return r, nil
	}
	h, ok, err := v.rd.Record(v.room, id)
	if err != nil || !ok {
		v.absent[id] = err == nil
		return nil, err
	}
	if r := v.keep(h); !v.hidden(r.author) {
		return r, nil
	}
	return nil, nil
}

const walkBatch = 32

// readAt returns the record at n. If that is not read yet it reads a batch of
// those that m says are to be read, and returns their positions too.
func (v *roomView) readAt(m *roomMail, k streamKey, n int64, idle bool) (*rec, []int64, error) {
	if n < 1 || n > v.contig[k] {
		return nil, nil, nil
	}
	if r := v.byPos[k][n]; r != nil {
		return r, nil, nil
	}
	batch := m.batch(k, n, v.contig[k], idle)
	hs, err := v.rd.ReadStream(v.room, k.author, k.epoch, batch)
	if err != nil {
		return nil, nil, err
	}
	for _, h := range hs {
		v.cache(h, nil)
	}
	return v.byPos[k][n], batch, nil
}

func (v *roomView) at(k streamKey, n int64, batch int) (*rec, error) {
	if n < 1 || n > v.contig[k] {
		return nil, nil
	}
	if r := v.byPos[k][n]; r != nil && r.wire != nil {
		return r, nil
	}
	hs, err := v.rd.RecordsFromN(v.room, k.author, k.epoch, n, batch)
	if err != nil {
		return nil, err
	}
	for _, h := range hs {
		v.keep(h)
	}
	return v.byPos[k][n], nil
}

func (v *roomView) refs(id string) ([]*rec, error) {
	if rs, ok := v.byRef[id]; ok {
		return rs, nil
	}
	hs, err := v.rd.ReadRefs(v.room, id)
	if err != nil {
		return nil, err
	}
	rs := make([]*rec, 0, len(hs))
	for _, h := range hs {
		if r := v.cache(h, nil); !v.hidden(r.author) {
			rs = append(rs, r)
		}
	}
	v.byRef[id] = rs
	return rs, nil
}

func (v *roomView) counted(id string, k core.Kind) ([]*rec, error) {
	rs, err := v.refs(id)
	if err != nil {
		return nil, err
	}
	var out []*rec
	for _, r := range rs {
		if r.f.Kind == k && r.effect == store.EffectOK {
			out = append(out, r)
		}
	}
	return out, nil
}
