package node

import (
	"hash/fnv"
	"math/rand/v2"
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
	index map[routeKey]*routePage
}

type routeKey struct {
	room   string
	gen    int64
	stream streamKey
	block  int64
}

type routePage struct {
	routeKey
	to [routeBlock]uint32 // zero means the ordinary walk must read this position
}

// Two read batches per page keep the destination array at 256 bytes.
// Zero is an absent hint. A zero checksum simply costs a normal read.
const routeBlock = 64

func routeLabel(agent string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(agent))
	return h.Sum32()
}

// Use the full key so overlapping streams can share the available space.
// The caller holds mu and never keeps a page after releasing it.
func (c *inboxRoutes) page(v *roomView, k streamKey, n int64, create bool) *routePage {
	key := routeKey{v.room, v.gen, k, (n - 1) / routeBlock}
	p := c.index[key]
	if p != nil || !create {
		return p
	}
	if c.index == nil {
		c.index = make(map[routeKey]*routePage)
	}

	// Reuse the block falling out of this stream's window first.
	old := key
	old.block -= int64(len(c.pages))
	p = c.index[old]
	if p == nil && len(c.index) == len(c.pages) {
		// Round-robin eviction would miss on every read of a repeating
		// scan just larger than the index.
		p = c.pages[rand.IntN(len(c.pages))]
	}
	if p == nil {
		p = new(routePage)
		c.pages[len(c.index)] = p
	} else {
		delete(c.index, p.routeKey)
	}
	*p = routePage{routeKey: key}
	c.index[key] = p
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
	// A scan longer than the window must not evict the tail on every pass.
	last := (v.contig[k] - 1) / routeBlock
	for i := range rows {
		h := &rows[i]
		f := &h.Fields
		if f.Kind != core.KindMessage || len(f.To) != 1 || len(f.Links) != 0 {
			continue
		}
		n := start + int64(i)
		if last-(n-1)/routeBlock >= int64(len(c.pages)) {
			continue
		}
		if f.Room != v.room || f.Seq != n || f.Epoch != k.epoch || h.Author != k.author {
			continue
		}
		if p == nil || p.block != (n-1)/routeBlock {
			p = c.page(v, k, n, true)
		}
		p.to[(n-1)%routeBlock] = routeLabel(f.To[0].Agent)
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
	label := routeLabel(agent)
	var count int64
	for _, to := range p.to[(n-1)%routeBlock:] {
		if to == 0 || to == label {
			break
		}
		count++
	}
	return min(count, v.contig[k]-n+1)
}
