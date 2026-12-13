package peer

// The listener's counts: the pools a connection is counted in, and the
// budgets a failed handshake or session proof spends.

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

// MemberHandler, if the handler has it, says whether a key is now a
// member of a room held here (node.Rooms.SharesRoom). Without it every
// key counts as a member.
type MemberHandler interface {
	SharesRoom(node string) bool
}

// srcCount is one of the groups a connection's source is counted in, with
// the most connections outside the members' pool that group may hold.
type srcCount struct {
	key string
	max int
}

// sourceCounts are the groups addr is counted in: an IPv4 address; or an
// IPv6 /64, /56 and /48, since one customer of an IPv6 network is often
// given a /56 or a /48 and can use every address in it.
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

// limitListener counts accepted connections in three pools, and does
// their TLS handshakes. A connection starts pending: it holds one of
// maxPendingConns slots, and a slot of each of its source's groups
// (sourceCounts), while its handshake and the membership lookup after it
// run, for handshakeTimeout at most. When those are full, a source group
// (IPv4 address or IPv6 /64) that completed a member's handshake lately
// may use one of maxKnownPending slots kept for such groups, at most
// maxKnownPerGroup at once, whatever its /56 and /48 hold. A connection
// there that does not prove a member's key is closed, and its group is
// no longer known. A connection that finds no slot is closed at once, so
// the queue of the operating system never fills behind a busy listener.
// Once the handshake has proved the client's key, the connection moves to
// the members' pool (maxConns, at most maxPerKey of one key) or to the
// strangers' pool (maxStrangerConns, still counted against its source);
// with no room there it is closed. A stranger's connection lives
// strangerLife at most, serves one request at a time, and every response
// on it closes it (guard). Membership is checked again for every request
// (limitConn.classify). A slot frees when its connection is closed
// (exactly once).
type limitListener struct {
	raw    net.Listener
	cfg    *tls.Config
	id     *Identity // signs the server's session proof
	member func(string) bool
	ready  chan net.Conn
	errc   chan error
	ctx    context.Context // ends when the listener is closed
	stop   context.CancelFunc
	wg     sync.WaitGroup // run and the handshakes it started

	mu                 sync.Mutex
	pending, known     int // handshakes in the shared slots, and in those kept for known member sources
	members, strangers int
	lookups            int            // membership lookups after a handshake still running
	perKey             map[string]int // members' connections per key
	per                map[string]int // pending (shared slots) and stranger connections per source group
	knownPer           map[string]int // handshakes in the kept slots per source group
	recent             *node.Recent[time.Time]
	said               atomic.Int64 // unix nanoseconds of the last Info line about a refusal
	failMu             sync.Mutex
	failSrc            map[string]*failBucket // failed handshakes charged per source group
	failAll            failBucket             // and all sources together
}

// A failed handshake or session proof costs the listener an ML-KEM-1024
// exchange, an ML-DSA-87 signature and a composite verification, so a
// source that loops them is cut off by a token bucket charged only on a
// failure: a source's own (per group), and one for all sources. Successful
// connections are never charged, so many machines behind one address
// are not throttled by each other's successes.
var (
	failBurst, failPerSec       = 16.0, 2.0
	failAllBurst, failAllPerSec = 64.0, 16.0
	maxFailSources              = 4096
	failClock                   = time.Now
	failCharged                 func() // a test's hook: called after each charge
)

type failBucket struct {
	tokens float64
	at     time.Time
	scale  float64 // times the base burst and rate; 0 means 1
}

func (b *failBucket) burst(base float64) float64 { return base * max(b.scale, 1) }

// level refills b to now and returns its tokens; the first call fills it.
// Another call with an earlier time refills nothing.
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

// failScale is how many times a group's budget the group of max slots
// gets: a /56 or a /48 holds several /64s.
func failScale(max int) float64 { return max2(1, float64(max)/float64(maxPerSource)) }

func max2(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
