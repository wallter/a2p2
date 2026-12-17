package peer

import (
	"context"
	"crypto/tls"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

type MemberHandler interface {
	SharesRoom(node string) bool
}

type srcCount struct {
	key string
	max int
}

func sourceCounts(addr string) []srcCount {
	g := node.SourceGroup(addr)
	out := []srcCount{{g, maxPerSource}}
	p, err := netip.ParsePrefix(g)
	if err != nil || !p.Addr().Is6() {
		return out
	}
	for _, w := range []struct{ bits, max int }{{56, maxPerSlash56}, {48, maxPerSlash48}} {
		if q, err := p.Addr().Prefix(w.bits); err == nil {
			out = append(out, srcCount{q.String(), w.max})
		}
	}
	return out
}

type limitListener struct {
	raw    net.Listener
	cfg    *tls.Config
	id     *Identity
	member func(string) bool
	ready  chan net.Conn
	errc   chan error
	ctx    context.Context
	stop   context.CancelFunc
	wg     sync.WaitGroup

	mu                 sync.Mutex
	pending, known     int
	members, strangers int
	lookups            int
	perKey             map[string]int
	per                map[string]int
	knownPer           map[string]int
	recent             *node.Recent[time.Time]
	said               atomic.Int64
	failMu             sync.Mutex
	failSrc            map[string]*failBucket
	failAll            failBucket
}

var (
	failBurst, failPerSec       = 16.0, 2.0
	failAllBurst, failAllPerSec = 64.0, 16.0
	maxFailSources              = 4096
	failClock                   = time.Now
	failCharged                 func()
)

type failBucket struct {
	tokens float64
	at     time.Time
	scale  float64
}

func (b *failBucket) burst(base float64) float64 { return base * max(b.scale, 1) }

func (b *failBucket) level(now time.Time, burst, rate float64) float64 {
	if b.at.IsZero() {
		b.tokens = burst
		b.at = now
	} else if d := now.Sub(b.at).Seconds(); d > 0 {
		b.tokens = min(burst, b.tokens+d*rate)
		b.at = now
	}
	return b.tokens
}

func failScale(slots int) float64 { return max(1, float64(slots)/float64(maxPerSource)) }
