// What is written down about what a peer holds. An answer that arrives late does
// not overwrite a newer one.

package node

import (
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func openingRows(resp *wire.PullResponse, own summary, old map[string]store.Observation) []store.Observation {
	rows := make([]store.Observation, len(resp.Authors))
	for i, a := range resp.Authors {
		d := resp.Digests[a]
		rows[i] = store.Observation{Author: a, Digest: d}
		switch {
		case d == "":
			rows[i].Detail = []wire.StreamDetail{}
		case own.digests[a] == d:
			rows[i].Detail = own.detail[a]
		case old[a].Digest == d:
			rows[i].Detail = old[a].Detail
		}
	}
	return rows
}

func detailRows(detail map[string][]wire.StreamDetail) []store.Observation {
	var out []store.Observation
	for _, a := range sortedIDs(detail) {
		o := store.Observation{Author: a, Detail: detail[a]}
		if len(o.Detail) > 0 {
			o.Digest = wire.Digest(o.Detail)
		} else {
			o.Detail = []wire.StreamDetail{}
		}
		out = append(out, o)
	}
	return out
}

func observedMap(obs []store.Observation) (map[string]store.Observation, *store.PeerLog) {
	m := map[string]store.Observation{}
	var log *store.PeerLog
	for _, o := range obs {
		if o.Author == "" {
			log = o.Log
			continue
		}
		m[o.Author] = o
	}
	return m, log
}

func (x *Exchange) next() int64 {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.made++
	return x.made
}

func (x *Exchange) later(room, peer string, n int64) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return n > x.latest[[2]string{room, peer}]
}

func (x *Exchange) stored(room, peer string, n int64) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if k := [2]string{room, peer}; n > x.latest[k] {
		x.latest[k] = n
	}
}

func observe(tx *store.Tx, room, peer string, st members.State, rows []store.Observation, log store.PeerLog, at time.Time,
	whole bool) error {
	all := append(slices.Clone(rows), store.Observation{Author: "", Log: &log})
	write := tx.ObservePart
	if whole {
		write = tx.Observe
	}
	if err := write(room, peer, at, all); err != nil {
		return err
	}
	for _, o := range rows {
		if !slices.Contains(st.Admitted, o.Author) || o.Detail == nil {
			continue
		}
		known := map[string]int64{}
		for _, s := range o.Detail {
			known[s.E] = s.C
		}
		if err := tx.NoteKnown(room, peer, o.Author, known, at); err != nil {
			return err
		}
	}
	return nil
}
