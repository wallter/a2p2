package peer

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
)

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
		for k, b := range l.failSrc {
			if b.level(now, b.burst(failBurst), failPerSec*max(b.scale, 1)) >= b.burst(failBurst) {
				delete(l.failSrc, k)
			}
		}
	}
	for _, s := range c.srcs {
		b := l.failSrc[s.key]
		if b == nil {
			if len(l.failSrc) >= maxFailSources {
				continue
			}
			b = &failBucket{scale: failScale(s.max)}
			l.failSrc[s.key] = b
		}
		b.level(now, b.burst(failBurst), failPerSec*b.scale)
		b.tokens--
	}
	l.failAll.level(now, failAllBurst, failAllPerSec)
	l.failAll.tokens = max(l.failAll.tokens-1, 0)
}

func newLimitListener(ln net.Listener, cfg *tls.Config, id *Identity, member func(string) bool) *limitListener {
	ctx, stop := context.WithCancel(context.Background())
	l := &limitListener{raw: ln, cfg: cfg, id: id, member: member, ready: make(chan net.Conn), errc: make(chan error, 1),
		ctx: ctx, stop: stop, perKey: map[string]int{}, per: map[string]int{}, knownPer: map[string]int{},
		recent: addrbook.NewRecent[time.Time](maxKnownSources)}
	l.wg.Go(l.run)
	return l
}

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

func (l *limitListener) run() {
	var delay time.Duration
	for {
		c, err := l.raw.Accept()
		if err != nil {
			if l.ctx.Err() != nil {
				return
			}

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

func (l *limitListener) knownSource(group string) bool {
	t := l.recent.Get(group)
	return t != nil && time.Since(*t) < knownSourceLife
}

func (l *limitListener) handshake(c *limitConn) {
	tc := tls.Server(c, l.cfg)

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
	proven, err := serverHello(tc, l.id)
	if err != nil {
		l.failed(c)
		l.refused("no session proof of the certificate's identity")
		drop()
		return
	}
	key := proven.NodeID()
	member, ok := l.isMember(key, deadline)
	if !ok {
		l.failed(c)
		l.refused("the membership lookup did not finish within the handshake deadline")
		drop()
		return
	}
	if !member {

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

func (l *limitListener) unsource(c *limitConn) {
	for _, s := range c.srcs {
		if l.per[s.key]--; l.per[s.key] <= 0 {
			delete(l.per, s.key)
		}
	}
}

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

func (l *limitListener) refused(why string) {
	now, last := time.Now().UnixNano(), l.said.Load()
	lvl := slog.LevelDebug
	if now-last >= int64(time.Minute) && l.said.CompareAndSwap(last, now) {
		lvl = slog.LevelInfo
	}
	slog.Log(context.Background(), lvl, "peer connection refused", "why", why)
}
