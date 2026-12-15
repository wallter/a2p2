package node

import (
	"hash/maphash"
	"sync"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// Within one room generation a held stream position never changes its
// signed header. Only an unlinked message to one label can be ruled out
// here. Everything else, including every possible match, goes to decide.
// No text, expiry state, receipt or reading level survives the transaction
// in this index.
type inboxRoutes struct {
	mu    sync.Mutex
	pages [256]*routePage
}

type routePage struct {
	room   string
	gen    int64
	stream streamKey
	block  int64
	to     [walkBatch]uint64 // zero means the ordinary walk must read this position
}

var routeSeed = maphash.MakeSeed()

// Spread streams around the ring, keeping consecutive blocks adjacent.
// The hash chooses a slot only. All keys must match before a skip.
func (c *inboxRoutes) page(v *roomView, k streamKey, n int64, create bool) *routePage {
	block := (n - 1) / walkBatch
	slot := (maphash.String(routeSeed, k.epoch) + uint64(block)) % uint64(len(c.pages))
	p := c.pages[slot]
	if p != nil && p.block == block && p.gen == v.gen && p.stream == k && p.room == v.room {
		return p
	}
	if !create {
		return nil
	}
	p = &routePage{room: v.room, gen: v.gen, stream: k, block: block}
	c.pages[slot] = p
	return p
}

// remember records only the immutable destination of a decoded position.
// Header changes such as replacements are separate records.
func (c *inboxRoutes) remember(v *roomView, k streamKey, start int64, rows []store.ReadRecord) {
	if c == nil || v.gen == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var p *routePage
	// A scan longer than the ring must not evict the tail on every pass.
	last := (v.contig[k] - 1) / walkBatch
	for i := range rows {
		h := &rows[i]
		f := &h.Fields
		if f.Kind != core.KindMessage || len(f.To) != 1 || len(f.Links) != 0 {
			continue
		}
		n := start + int64(i)
		if last-(n-1)/walkBatch >= int64(len(c.pages)) {
			continue
		}
		if f.Room != v.room || f.Seq != n || f.Epoch != k.epoch || h.Author != k.author {
			continue
		}
		if p == nil || p.block != (n-1)/walkBatch {
			p = c.page(v, k, n, true)
		}
		p.to[(n-1)%walkBatch] = maphash.String(routeSeed, f.To[0].Agent)
	}
}

// nextCandidate stops at a possible match or the first unknown position.
// Already decoded records are cheaper to check directly than through the
// shared index. Neither lookup moves a stored cursor.
func (v *roomView) nextCandidate(k streamKey, n int64, agent string) int64 {
	for v.byPos[k][n] == nil {
		skip := v.routes.skip(v, k, n, agent)
		if skip == 0 {
			break
		}
		n += skip
	}
	return n
}

// skip returns the length of the known irrelevant prefix within one page.
// A different label alone proves irrelevance even for remote messages.
func (c *inboxRoutes) skip(v *roomView, k streamKey, n int64, agent string) int64 {
	if c == nil || v.gen == 0 || n < 1 || n > v.contig[k] {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.page(v, k, n, false)
	if p == nil {
		return 0
	}
	// Different hashes prove different labels. Equal hashes (including
	// collisions) always go through the full reader.
	label := maphash.String(routeSeed, agent)
	var count int64
	for _, to := range p.to[(n-1)%walkBatch:] {
		if to == 0 || to == label {
			break
		}
		count++
	}
	return min(count, v.contig[k]-n+1)
}
