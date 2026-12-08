package peer

// The link server's acceptance clock and nonce caches (PROTOCOL 11.5).
// One lock covers the clock and both caches, members' and strangers', so
// that a lookup (step 5) and a claim (step 8) see one state: two copies of
// a request racing, or a copy replayed after its sender became a member,
// cannot both be claimed. A claim is never released and never evicted;
// an entry leaves only once the clock has passed its time by the window,
// when the same time is no longer fresh.

import (
	"container/heap"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// claimResult is the outcome of a claim at step 8.
type claimResult int

const (
	claimed     claimResult = iota
	claimReplay             // already claimed, or no longer fresh
	claimFull               // the cache that would hold it is full
)

// nonceKey is (node, n); the run is the server's own, one per cache.
type nonceKey struct{ node, n string }

type nonceEntry struct {
	exp    time.Time // t + window: kept while the clock is at or before it
	key    nonceKey
	member bool
}

// nonceHeap orders entries by expiry.
type nonceHeap []nonceEntry

func (h nonceHeap) Len() int           { return len(h) }
func (h nonceHeap) Less(i, j int) bool { return h[i].exp.Before(h[j].exp) }
func (h nonceHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *nonceHeap) Push(x any)        { *h = append(*h, x.(nonceEntry)) }
func (h *nonceHeap) Pop() any {
	old := *h
	e := old[len(old)-1]
	*h = old[:len(old)-1]
	return e
}

// nonceCache is the acceptance clock and the claimed nonces of one run.
type nonceCache struct {
	mu   sync.Mutex
	wall func() time.Time
	// last is the acceptance clock: the largest wall-clock reading seen,
	// so it never goes back.
	last    time.Time
	claims  map[nonceKey]bool // value: in the members' cache
	perNode map[string]int    // members' entries per node
	members int               // members' entries in all
	strange int               // strangers' entries
	exp     nonceHeap
}

func newNonceCache(wall func() time.Time) *nonceCache {
	return &nonceCache{wall: wall, claims: map[nonceKey]bool{}, perNode: map[string]int{}}
}

// tick advances the clock to the wall clock if that is later, drops the
// entries it has passed and returns it. Under mu. The wall reading is
// stripped of its monotonic part: the clock is compared with request
// times, which have none, and must not go back in wall terms.
func (c *nonceCache) tick() time.Time {
	if w := c.wall().Round(0); w.After(c.last) {
		c.last = w
	}
	for len(c.exp) > 0 && c.last.After(c.exp[0].exp) {
		e := heap.Pop(&c.exp).(nonceEntry)
		delete(c.claims, e.key)
		if e.member {
			c.members--
			if c.perNode[e.key.node]--; c.perNode[e.key.node] <= 0 {
				delete(c.perNode, e.key.node)
			}
		} else {
			c.strange--
		}
	}
	return c.last
}

// now is the acceptance clock.
func (c *nonceCache) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tick()
}

// fresh reports whether t is within the window of now, either way.
func fresh(now, t time.Time) bool {
	return !t.Before(now.Add(-core.ILinkWindow)) && !t.After(now.Add(core.ILinkWindow))
}

// freshNow reports whether t is fresh by the acceptance clock (step 3).
func (c *nonceCache) freshNow(t time.Time) bool {
	return fresh(c.now(), t)
}

// seen is step 5: whether (node, n) is claimed, in either cache. A lookup
// only; it claims nothing.
func (c *nonceCache) seen(node, n string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tick()
	_, ok := c.claims[nonceKey{node, n}]
	return ok
}

// claim is step 8: under the one lock, t still fresh and (node, n) not
// claimed in either cache; then claimed in the members' cache or the
// strangers', within its caps.
func (c *nonceCache) claim(node, n string, t time.Time, member bool) claimResult {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.tick()
	k := nonceKey{node, n}
	if _, ok := c.claims[k]; ok || !fresh(now, t) {
		return claimReplay
	}
	if member {
		if c.perNode[node] >= ilinkNoncePerMember || c.members >= ilinkNonceMembers {
			return claimFull
		}
		c.perNode[node]++
		c.members++
	} else {
		if c.strange >= ilinkNonceStrangers {
			return claimFull
		}
		c.strange++
	}
	c.claims[k] = member
	heap.Push(&c.exp, nonceEntry{exp: t.Add(core.ILinkWindow), key: k, member: member})
	return claimed
}

// size is the entries held, members' and strangers' (tests).
func (c *nonceCache) size() (int, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.members, c.strange
}
