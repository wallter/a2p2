package peer

// The limiting listener: throttling, handshakes, session proofs, and
// the pools and slots of its connections.

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

// throttled says whether a new connection from srcs is to be closed at
// once: a group of its source has no token left, or the global bucket is
// empty and the source is not one a member's handshake completed from. A
// known source is held only to its own /64's budget, not to the /56's or
// /48's, which a neighbour's failures can spend.
func (l *limitListener) throttled(srcs []srcCount) bool {
	l.mu.Lock()
	known := l.knownSource(srcs[0].key)
	l.mu.Unlock()
	l.failMu.Lock()
	defer l.failMu.Unlock()
	now := failClock()
	for i, s := range srcs {
		if i > 0 && known {
			break
		}
		if b := l.failSrc[s.key]; b != nil && b.level(now, b.burst(failBurst), failPerSec*max(b.scale, 1)) < 1 {
			return true
		}
	}
	return l.failAll.level(now, failAllBurst, failAllPerSec) < 1 && !known
}

// failed charges one failed handshake or session proof, or one handshake
// that proved the key of a machine in no room here, to c's source groups
// and to all sources.
func (l *limitListener) failed(c *limitConn) {
	if failCharged != nil {
		defer failCharged()
	}
	l.failMu.Lock()
	defer l.failMu.Unlock()
	now := failClock()
	if l.failSrc == nil {
		l.failSrc = map[string]*failBucket{}
	}
	if len(l.failSrc) >= maxFailSources {
		for k, b := range l.failSrc { // refilled buckets carry no debt
			if b.level(now, b.burst(failBurst), failPerSec*max(b.scale, 1)) >= b.burst(failBurst) {
				delete(l.failSrc, k)
			}
		}
	}
	for _, s := range c.srcs {
		b := l.failSrc[s.key]
		if b == nil {
			if len(l.failSrc) >= maxFailSources {
				continue // the global bucket still counts it
			}
			b = &failBucket{scale: failScale(s.max)}
			l.failSrc[s.key] = b
		}
		b.level(now, b.burst(failBurst), failPerSec*b.scale)
		b.tokens--
	}
	l.failAll.level(now, failAllBurst, failAllPerSec)
	l.failAll.tokens = max(l.failAll.tokens-1, 0) // no debt: it clears at the refill rate
}

func newLimitListener(ln net.Listener, cfg *tls.Config, id *Identity, member func(string) bool) *limitListener {
	ctx, stop := context.WithCancel(context.Background())
	l := &limitListener{raw: ln, cfg: cfg, id: id, member: member, ready: make(chan net.Conn), errc: make(chan error, 1),
		ctx: ctx, stop: stop, perKey: map[string]int{}, per: map[string]int{}, knownPer: map[string]int{},
		recent: node.NewRecent[time.Time](maxKnownSources)}
	l.wg.Go(l.run)
	return l
}

// Accept returns the next connection whose handshake is done and that
// has a slot.
func (l *limitListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ready:
		return c, nil
	case err := <-l.errc:
		return nil, err
	case <-l.ctx.Done():
		return nil, net.ErrClosed
	}
}

func (l *limitListener) Addr() net.Addr { return l.raw.Addr() }

func (l *limitListener) Close() error {
	l.stop()
	return l.raw.Close()
}

// run accepts connections from the operating system until the listener
// closes, and starts a handshake for each that finds a slot.
func (l *limitListener) run() {
	var delay time.Duration
	for {
		c, err := l.raw.Accept()
		if err != nil {
			if l.ctx.Err() != nil {
				return
			}
			// Out of file descriptors and the like: wait and go on, as
			// http.Server does.
			var te interface{ Temporary() bool }
			if errors.As(err, &te) && te.Temporary() {
				delay = min(max(2*delay, 5*time.Millisecond), time.Second)
				select {
				case <-time.After(delay):
					continue
				case <-l.ctx.Done():
					return
				}
			}
			l.errc <- err
			return
		}
		delay = 0
		if l.throttled(sourceCounts(c.RemoteAddr().String())) {
			c.Close()
			l.refused("a source that failed too many handshakes, or too many sources failing")
			continue
		}
		lc, why := l.take(c)
		if lc == nil {
			c.Close()
			l.refused(why)
			continue
		}
		l.wg.Go(func() { l.handshake(lc) })
	}
}

// take gives c a pending slot, or says why there is none: a shared slot
// if each of its source groups is within its share, else a slot kept for
// known member sources, which counts in none of the shared groups.
func (l *limitListener) take(c net.Conn) (*limitConn, string) {
	srcs := sourceCounts(c.RemoteAddr().String())
	l.mu.Lock()
	defer l.mu.Unlock()
	fair := true
	for _, s := range srcs {
		if l.per[s.key] >= s.max {
			fair = false
		}
	}
	lc := &limitConn{Conn: c, l: l, srcs: srcs}
	g := srcs[0].key
	switch {
	case fair && l.pending < maxPendingConns:
		l.pending++
		for _, s := range srcs {
			l.per[s.key]++
		}
	case l.known < maxKnownPending && l.knownPer[g] < maxKnownPerGroup && l.knownSource(g):
		l.known++
		l.knownPer[g]++
		lc.knownSlot = true
	case !fair:
		return nil, "a source over its share of inbound connections"
	default:
		return nil, "the handshake slots are full"
	}
	return lc, ""
}

// unknown gives back c's kept slot; l.mu is held. Unless c proved a
// member's key, its group is no longer known: only a member's handshake
// through the shared slots makes it known again.
func (l *limitListener) unknown(c *limitConn, proved bool) {
	g := c.srcs[0].key
	l.known--
	if l.knownPer[g]--; l.knownPer[g] <= 0 {
		delete(l.knownPer, g)
	}
	if !proved {
		l.recent.Delete(g)
	}
}

// knownSource says whether a member's handshake from group completed
// within knownSourceLife; l.mu is held.
func (l *limitListener) knownSource(group string) bool {
	t := l.recent.Get(group)
	return t != nil && time.Since(*t) < knownSourceLife
}

// handshake completes c's TLS handshake, the session proof (serverHello)
// and the membership lookup of the key proven, all within
// handshakeTimeout, and places it in its pool; Accept then returns it. A
// connection whose client does not prove its identity key never reaches
// a pool or a route.
func (l *limitListener) handshake(c *limitConn) {
	tc := tls.Server(c, l.cfg)
	// A connection refused here is closed through c: its slot is given
	// back, then the socket is closed. No TLS close alert is written
	// (tc.Close would write one under a fresh five-second write deadline,
	// so a peer that never reads could hold the socket, a descriptor and
	// this goroutine, with no slot counted). The client sees the TLS
	// library's own fatal alert if the handshake itself failed, else a
	// closed connection (EOF or a reset); either is a transport failure
	// to it (PROTOCOL 4.6). Where the TLS library fails the handshake
	// itself, its alert can reach the client before the slot is free.
	drop := func() { _ = c.Close() }
	deadline := time.Now().Add(handshakeTimeout)
	_ = c.SetDeadline(deadline)
	ctx, cancel := context.WithDeadline(l.ctx, deadline)
	err := tc.HandshakeContext(ctx)
	cancel()
	if err != nil {
		l.failed(c)
		drop()
		return
	}
	proven, err := serverHello(tc, l.id) // under c's deadline
	if err != nil {
		l.failed(c)
		l.refused("no session proof of the certificate's identity")
		drop()
		return
	}
	key := proven.NodeID()
	member, ok := l.isMember(key, deadline)
	if !ok {
		l.failed(c) // the work was done, and no member is shown
		l.refused("the membership lookup did not finish within the handshake deadline")
		drop()
		return
	}
	if !member {
		// A stranger's handshake costs as much as a failed one.
		l.failed(c)
	}
	if err := c.enter(proven, member); err != nil {
		switch {
		case errors.Is(err, errNotMember):
			l.refused("a key that shares no room took a slot kept for members' sources; that source is no longer known")
		case !errors.Is(err, errPoolFull):
		case member:
			l.refused("the members' connection slots are full, or this key's share of them")
		default:
			l.refused("the connection slots of keys that share no room are full")
		}
		drop()
		return
	}
	_ = c.SetDeadline(time.Time{})
	select {
	case l.ready <- tc:
	case <-l.ctx.Done():
		drop()
	}
}

// isMember looks key up in the rooms, outside the locks since it may wait
// for them, and reports false for ok when the answer has not come by
// deadline. The lookup then goes on alone. Lookups running at once are
// bounded by twice the number of handshake slots, so stuck ones cannot
// pile up, and the handshakes after one deadline still get theirs.
func (l *limitListener) isMember(key string, deadline time.Time) (member, ok bool) {
	if l.member == nil {
		return true, true
	}
	l.mu.Lock()
	if l.lookups >= 2*(maxPendingConns+maxKnownPending) {
		l.mu.Unlock()
		return false, false
	}
	l.lookups++
	l.mu.Unlock()
	done := make(chan bool, 1)
	go func() {
		m := l.member(key)
		l.mu.Lock()
		l.lookups--
		l.mu.Unlock()
		done <- m
	}()
	t := time.NewTimer(time.Until(deadline))
	defer t.Stop()
	select {
	case m := <-done:
		return m, true
	case <-t.C:
	case <-l.ctx.Done():
	}
	return false, false
}

// unsource gives back c's slot of each of its source's groups; l.mu is
// held.
func (l *limitListener) unsource(c *limitConn) {
	for _, s := range c.srcs {
		if l.per[s.key]--; l.per[s.key] <= 0 {
			delete(l.per, s.key)
		}
	}
}

// addMember counts c, of key, in the members' pool if there is room; l.mu
// is held.
func (l *limitListener) addMember(c *limitConn, key string) bool {
	if l.members >= maxConns || l.perKey[key] >= maxPerKey {
		return false
	}
	l.members++
	l.perKey[key]++
	*l.recent.Use(c.srcs[0].key) = time.Now()
	return true
}

func (l *limitListener) dropMember(key string) {
	l.members--
	if l.perKey[key]--; l.perKey[key] <= 0 {
		delete(l.perKey, key)
	}
}

// refused logs a refused connection: at Debug, and at Info at most once
// a minute, so that a flood of them cannot fill the log.
func (l *limitListener) refused(why string) {
	now, last := time.Now().UnixNano(), l.said.Load()
	lvl := slog.LevelDebug
	if now-last >= int64(time.Minute) && l.said.CompareAndSwap(last, now) {
		lvl = slog.LevelInfo
	}
	slog.Log(context.Background(), lvl, "peer connection refused", "why", why)
}
