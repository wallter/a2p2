package peer

// The client's pacing: the budget of buffered bytes, and the waiting
// pull's hold estimate.

import (
	"context"
	"sync"
	"time"
)

// ---- buffered bytes ----

// byteBudget bounds the answer bytes buffered at once.
type byteBudget struct {
	mu   sync.Mutex
	free int64
	max  int64
	wake chan struct{}
}

func newByteBudget(n int64) *byteBudget {
	return &byteBudget{free: n, max: n, wake: make(chan struct{})}
}

// take reserves n bytes, waiting while they are not free; release gives
// them back (once).
func (b *byteBudget) take(ctx context.Context, n int64) (release func(), err error) {
	n = min(max(n, 0), b.max)
	for {
		b.mu.Lock()
		if b.free >= n {
			b.free -= n
			b.mu.Unlock()
			var once sync.Once
			return func() {
				once.Do(func() {
					b.mu.Lock()
					b.free += n
					close(b.wake)
					b.wake = make(chan struct{})
					b.mu.Unlock()
				})
			}, nil
		}
		w := b.wake
		b.mu.Unlock()
		select {
		case <-w:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// ---- the waiting pull's hold (PROTOCOL 11.10, DESIGN D) ----

// The hold estimate of one link URL: a transport estimate, in memory,
// never sent or stored.
var (
	holdStart  = 25 * time.Second
	holdFloor  = 10 * time.Second
	holdMax    = 55 * time.Second
	holdStep   = 5 * time.Second
	holdNear   = 2 * time.Second // two cuts within this of each other, this short of the hold
	holdFulls  = 10              // full holds before a step up
	holdExpiry = time.Hour       // after the last cut that lowered it
)

type holdEstimate struct {
	mu        sync.Mutex
	hold      time.Duration
	lastCut   time.Duration // elapsed of the previous cut; 0: none in a row
	loweredAt time.Time
	fulls     int
}

func (c *ILinkClient) hold(u string) *holdEstimate {
	c.mu.Lock()
	defer c.mu.Unlock()
	h := c.holds[u]
	if h == nil {
		if len(c.holds) >= maxClients {
			for o := range c.holds {
				delete(c.holds, o)
				break
			}
		}
		h = &holdEstimate{hold: holdStart}
		c.holds[u] = h
	}
	return h
}

// current is the hold to ask for now.
func (h *holdEstimate) current(now time.Time) time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expire(now)
	return h.hold
}

func (h *holdEstimate) expire(now time.Time) {
	if !h.loweredAt.IsZero() && now.Sub(h.loweredAt) >= holdExpiry {
		h.hold, h.loweredAt, h.lastCut, h.fulls = holdStart, time.Time{}, 0, 0
	}
}

// observe records how a waiting pull that asked for asked ended: signed,
// with a signed answer, after elapsed. Two cuts in a row (no signed
// answer) within holdNear of each other and at least holdNear short of
// the hold lower it to 80 % of that time, not below holdFloor; holdFulls
// answers that waited the whole hold raise it by holdStep, up to holdMax.
func (h *holdEstimate) observe(now time.Time, elapsed time.Duration, signed bool, asked time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expire(now)
	if signed {
		h.lastCut = 0
		if asked > 0 && elapsed >= asked-holdNear {
			if h.fulls++; h.fulls >= holdFulls {
				h.fulls = 0
				h.hold = min(holdMax, h.hold+holdStep)
			}
		}
		return
	}
	h.fulls = 0
	if elapsed > h.hold-holdNear {
		h.lastCut = 0 // not short of the hold: a timeout, not a cut
		return
	}
	prev := h.lastCut
	h.lastCut = elapsed
	if prev == 0 || (elapsed-prev).Abs() > holdNear {
		return
	}
	h.hold = max(holdFloor, min(elapsed, prev)*8/10)
	h.loweredAt = now
	h.lastCut = 0
}

// HoldFor is the current hold estimate of link URL u (status, tests).
func (c *ILinkClient) HoldFor(u string) time.Duration { return c.hold(u).current(c.now()) }
