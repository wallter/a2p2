package node

import (
	"math/rand/v2"
	"sync"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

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
	to [routeBlock]uint32
}

const routeBlock = 64

func routeLabel(agent string) uint32 {
	var h uint32 = 2166136261
	for i := range len(agent) {
		h ^= uint32(agent[i])
		h *= 16777619
	}
	return h
}

func (c *inboxRoutes) page(v *roomView, k streamKey, n int64, create bool) *routePage {
	key := routeKey{v.room, v.gen, k, (n - 1) / routeBlock}
	p := c.index[key]
	if p != nil || !create {
		return p
	}
	if c.index == nil {
		c.index = make(map[routeKey]*routePage)
	}

	old := key
	old.block -= int64(len(c.pages))
	p = c.index[old]
	if p == nil && len(c.index) == len(c.pages) {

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

func (c *inboxRoutes) remember(v *roomView, k streamKey, start int64, rows []store.ReadRecord) {
	if c == nil || v.gen == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var p *routePage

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
