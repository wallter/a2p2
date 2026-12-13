package peer

// The token buckets of the guard: one per node id, and the eviction of
// the buckets that have refilled.

import (
	"sync"
	"time"
)

// ---- rate limit ----

// Token bucket per node id. Variables so tests can tune them.
var (
	rateBurst   = 200.0
	ratePerSec  = 50.0
	rateMaxKeys = 1024
)

type bucket struct {
	tokens float64
	last   time.Time
}

type limiter struct {
	mu  sync.Mutex
	now func() time.Time
	m   map[string]*bucket
}

func newLimiter() *limiter { return &limiter{now: time.Now, m: map[string]*bucket{}} }

// limiters keeps members' buckets apart from those of keys that share no
// room here.
type limiters struct{ member, stranger *limiter }

func newLimiters() limiters { return limiters{member: newLimiter(), stranger: newLimiter()} }

func (l limiters) of(stranger bool) *limiter {
	if stranger {
		return l.stranger
	}
	return l.member
}

// The log budget per member key for refused requests at Info.
var (
	logRatePerSec = 0.1
	logBurst      = 5.0
)

func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b := l.m[key]
	if b == nil {
		if len(l.m) >= rateMaxKeys {
			l.evict(now)
		}
		if len(l.m) >= rateMaxKeys {
			return false // full of live keys: refuse the newest rather than drop one
		}
		b = &bucket{tokens: rateBurst, last: now}
		l.m[key] = b
	}
	b.tokens = min(rateBurst, b.tokens+now.Sub(b.last).Seconds()*ratePerSec)
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// evict drops buckets that have refilled: they carry no state. Live
// buckets are never dropped, so rotating keys cannot reset another's limit.
func (l *limiter) evict(now time.Time) {
	for k, b := range l.m {
		if b.tokens+now.Sub(b.last).Seconds()*ratePerSec >= rateBurst {
			delete(l.m, k)
		}
	}
}
