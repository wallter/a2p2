package peer

// The link server's limits (PROTOCOL 11.6). Behind an ingress every
// request comes from one address, and a forwarded address is another
// machine's word, so nothing here is per source: connection and header
// admission first, then budgets for refusals before verification, per
// claimed current member, for strangers, for verifications and their
// failures, for hello, and, after verification, body read slots.

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// The limits, with their arithmetic. Variables only so tests can change
// them.
var (
	// Step 0: open connections, and requests between handler entry and
	// the end of their envelope head (hello included). Header reading
	// before that is bounded by the connection cap, ilinkHeaderBytes and
	// ilinkHeadTimeout.
	ilinkMaxConns      = 512
	ilinkHeadAdmission = 128
	// Refusals at steps 1 to 5 (no signature checked): 256, 64 a second.
	ilinkEarlyBurst, ilinkEarlyRate = 256.0, 64.0
	// Per claimed node id that is a current member: 48, 24 a second.
	ilinkMemberBurst, ilinkMemberRate = 48.0, 24.0
	// Strangers' verifications, a budget refusals before step 6 never
	// spend: 16, 4 a second.
	ilinkStrangerBurst, ilinkStrangerRate = 16.0, 4.0
	// Every verification: 800, 400 a second; at 0.74 ms each (D75's
	// documented number) that is 0.3 of a core.
	ilinkVerifyBurst, ilinkVerifyRate = 800.0, 400.0
	// Strangers' failed verifications (as D79): 8, 2 a second, below the
	// strangers' own budget (16, 4 a second), so a stranger flood of bad
	// signatures empties it; while empty, strangers are refused before
	// step 7. Members' failures are not charged: a forged claim of a
	// member is bounded by that member's budget and cannot lock joiners
	// out.
	ilinkFailBurst, ilinkFailRate = 8.0, 2.0
	// hello answers, one composite signature each (0.46 to 0.96 ms):
	// 32, 8 a second, under 1 % of a core.
	ilinkHelloBurst, ilinkHelloRate = 32.0, 8.0
	// Verifications at once, and those that may wait up to a second.
	ilinkVerifyAtOnce = 8
	ilinkVerifyQueue  = 64
	ilinkVerifyWait   = time.Second
	// Step 9: body reads at once, per verified node, and the bytes they
	// may reserve together: 16 pull requests of 4 MiB is 64 MiB.
	ilinkBodySlots   = 16
	ilinkBodyPerNode = 2
	ilinkBodyBytes   = int64(64 << 20)
	// Of those, strangers together at most 4 slots and 16 MiB, so current
	// members always keep 12 slots and 48 MiB, whatever strangers stall.
	ilinkBodyStrangerSlots = 4
	ilinkBodyStrangerBytes = int64(16 << 20)
	// Nonce caches: a current member's at most its claimed budget over
	// the 240 s an entry can live (48 + 24 × 240 = 5,808, rounded up to
	// 6,144), 262,144 in all; strangers share 8,192 (16 + 4 × 240 =
	// 976, with room for joins in flight).
	ilinkNoncePerMember = 6144
	ilinkNonceMembers   = 262144
	ilinkNonceStrangers = 8192
	// Deadlines: headers and the envelope head 5 s, BODY 30 s, idle
	// connections 120 s; a write 30 s (a waiting pull's wait_ms more).
	ilinkHeadTimeout  = 5 * time.Second
	ilinkBodyTimeout  = 30 * time.Second
	ilinkIdleTimeout  = 120 * time.Second
	ilinkWriteTimeout = 30 * time.Second
	// The wait a signed 503 at steps 8 and 9 asks for.
	ilinkBusyWait = time.Second
)

// ilinkBucket is one token bucket: burst, rate a second, on clock now.
type ilinkBucket struct {
	mu          sync.Mutex
	now         func() time.Time
	rate, burst float64
	tokens      float64
	last        time.Time
}

func newILinkBucket(now func() time.Time, burst, rate float64) *ilinkBucket {
	return &ilinkBucket{now: now, rate: rate, burst: burst, tokens: burst}
}

// refill brings the bucket to now. Under mu.
func (b *ilinkBucket) refill() {
	now := b.now()
	if !b.last.IsZero() && now.After(b.last) {
		b.tokens = min(b.burst, b.tokens+now.Sub(b.last).Seconds()*b.rate)
	}
	if b.last.IsZero() || now.After(b.last) {
		b.last = now
	}
}

// take spends a token, or reports false and spends nothing.
func (b *ilinkBucket) take() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refill()
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// give returns a token taken from a request a later budget refused.
func (b *ilinkBucket) give() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.tokens = min(b.burst, b.tokens+1)
}

// empty reports whether no token is there now, spending none.
func (b *ilinkBucket) empty() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refill()
	return b.tokens < 1
}

// full reports whether the bucket is full again: it can be forgotten.
func (b *ilinkBucket) full() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refill()
	return b.tokens >= b.burst
}

// memberBuckets holds a claimed-member bucket for each node id that is a
// current member (isMember), and only for those: a node that leaves the
// set loses its bucket at the next sweep, so the table is bounded by the
// members of the rooms held here.
type memberBuckets struct {
	mu       sync.Mutex
	now      func() time.Time
	isMember func(string) bool
	m        map[string]*ilinkBucket
	sweepAt  int
}

func newMemberBuckets(now func() time.Time, isMember func(string) bool) *memberBuckets {
	return &memberBuckets{now: now, isMember: isMember, m: map[string]*ilinkBucket{}, sweepAt: 1024}
}

// take charges one claim of node, a current member.
func (mb *memberBuckets) take(node string) bool {
	mb.mu.Lock()
	b := mb.m[node]
	if b == nil {
		if len(mb.m) >= mb.sweepAt {
			for n, o := range mb.m {
				if !mb.isMember(n) || o.full() {
					delete(mb.m, n)
				}
			}
			mb.sweepAt = max(1024, 2*len(mb.m))
		}
		b = newILinkBucket(mb.now, ilinkMemberBurst, ilinkMemberRate)
		mb.m[node] = b
	}
	mb.mu.Unlock()
	return b.take()
}

// give returns a token taken from node's bucket.
func (mb *memberBuckets) give(node string) {
	mb.mu.Lock()
	b := mb.m[node]
	mb.mu.Unlock()
	if b != nil {
		b.give()
	}
}

// size is the number of buckets kept (tests).
func (mb *memberBuckets) size() int {
	mb.mu.Lock()
	defer mb.mu.Unlock()
	return len(mb.m)
}

// verifyGate bounds verifications at once: ilinkVerifyAtOnce run, up to
// ilinkVerifyQueue more wait at most ilinkVerifyWait.
type verifyGate struct {
	sem    chan struct{}
	queued atomic.Int64
}

func newVerifyGate() *verifyGate { return &verifyGate{sem: make(chan struct{}, ilinkVerifyAtOnce)} }

func (g *verifyGate) enter(ctx context.Context) bool {
	select {
	case g.sem <- struct{}{}:
		return true
	default:
	}
	if g.queued.Add(1) > int64(ilinkVerifyQueue) {
		g.queued.Add(-1)
		return false
	}
	defer g.queued.Add(-1)
	t := time.NewTimer(ilinkVerifyWait)
	defer t.Stop()
	select {
	case g.sem <- struct{}{}:
		return true
	case <-t.C:
	case <-ctx.Done():
	}
	return false
}

func (g *verifyGate) leave() { <-g.sem }

// bodySlots admits verified requests to read their BODY (step 9):
// ilinkBodySlots at once, ilinkBodyPerNode per verified node, and the
// bytes each may read reserved against ilinkBodyBytes, all before a byte
// of BODY is read; strangers together within ilinkBodyStrangerSlots and
// ilinkBodyStrangerBytes of those.
type bodySlots struct {
	mu     sync.Mutex
	n      int
	per    map[string]int
	bytes  int64
	sn     int   // strangers' slots
	sbytes int64 // strangers' bytes
}

func newBodySlots() *bodySlots { return &bodySlots{per: map[string]int{}} }

// take admits one read of up to bytes for node, a current member or not,
// or reports false.
func (s *bodySlots) take(node string, bytes int64, member bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.n >= ilinkBodySlots || s.per[node] >= ilinkBodyPerNode || s.bytes+bytes > ilinkBodyBytes {
		return false
	}
	if !member && (s.sn >= ilinkBodyStrangerSlots || s.sbytes+bytes > ilinkBodyStrangerBytes) {
		return false
	}
	s.n++
	s.per[node]++
	s.bytes += bytes
	if !member {
		s.sn++
		s.sbytes += bytes
	}
	return true
}

func (s *bodySlots) give(node string, bytes int64, member bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n--
	s.bytes -= bytes
	if s.per[node]--; s.per[node] <= 0 {
		delete(s.per, node)
	}
	if !member {
		s.sn--
		s.sbytes -= bytes
	}
}

// strangers reports the strangers' slots and bytes taken (tests).
func (s *bodySlots) strangers() (int, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sn, s.sbytes
}

// inUse reports the slots and bytes taken (tests).
func (s *bodySlots) inUse() (int, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.n, s.bytes
}

// connCap is the listener's connection cap (step 0): past ilinkMaxConns
// open connections, a new one is closed at once.
type connCap struct {
	net.Listener
	open atomic.Int64
	max  int64
}

func newConnCap(ln net.Listener) *connCap { return &connCap{Listener: ln, max: int64(ilinkMaxConns)} }

func (l *connCap) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if l.open.Add(1) > l.max {
			l.open.Add(-1)
			c.Close()
			continue
		}
		return &cappedConn{Conn: c, l: l}, nil
	}
}

// cappedConn gives its place back once, when it is closed.
type cappedConn struct {
	net.Conn
	l    *connCap
	once sync.Once
}

func (c *cappedConn) Close() error {
	c.once.Do(func() { c.l.open.Add(-1) })
	return c.Conn.Close()
}
