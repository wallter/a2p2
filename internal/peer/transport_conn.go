package peer

import (
	"errors"
	"net"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

type connPool int

const (
	poolPending connPool = iota
	poolMember
	poolStranger
	poolClosed
)

var (
	errPoolFull  = errors.New("peer: no free connection slot for this key")
	errNotMember = errors.New("peer: a slot kept for members' sources taken by a key that is not a member")
)

type limitConn struct {
	net.Conn
	l         *limitListener
	srcs      []srcCount
	knownSlot bool

	mu       sync.Mutex
	key      string
	proven   *core.PublicKey
	member   bool
	pool     connPool
	revoked  bool
	timer    *time.Timer
	inflight int
}

func (c *limitConn) enter(proven *core.PublicKey, member bool) error {
	key := proven.NodeID()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pool != poolPending {
		return net.ErrClosed
	}
	c.key, c.proven, c.member = key, proven, member
	l := c.l
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case member && l.addMember(c, key):
		if c.knownSlot {
			l.unknown(c, true)
		} else {
			l.pending--
			l.unsource(c)
		}
		c.pool = poolMember
		return nil
	case !member && c.knownSlot:
		return errNotMember
	case !member && l.strangers < maxStrangerConns:
		l.strangers++
		l.pending--
		c.pool = poolStranger
		c.timer = time.AfterFunc(strangerLife, func() { _ = c.Close() })
		return nil
	}
	return errPoolFull
}

func (c *limitConn) classify() bool {
	c.mu.Lock()
	key, pool := c.key, c.pool
	c.mu.Unlock()
	if pool != poolMember && pool != poolStranger {
		return true
	}
	member := c.l.member == nil || c.l.member(key)
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.pool == poolMember && !member && !c.revoked:
		c.revoked = true
		c.timer = time.AfterFunc(strangerLife, func() { _ = c.Close() })
	case c.pool == poolMember && member && c.revoked:

		c.revoked = false
		c.timer.Stop()
		c.timer = nil
	case c.pool == poolStranger && member:
		l := c.l
		l.mu.Lock()
		if l.addMember(c, key) {
			l.strangers--
			l.unsource(c)
			c.pool = poolMember
			c.timer.Stop()
			c.timer = nil
		}
		l.mu.Unlock()
	}
	return c.pool != poolMember || c.revoked
}

func (c *limitConn) stranger() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pool != poolMember || c.revoked
}

func (c *limitConn) begin(stranger bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if stranger && c.inflight >= 1 {
		return false
	}
	c.inflight++
	return true
}

func (c *limitConn) end() {
	c.mu.Lock()
	c.inflight--
	c.mu.Unlock()
}

func (c *limitConn) Close() error {
	c.release()
	return c.Conn.Close()
}

func (c *limitConn) release() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pool == poolClosed {
		return
	}
	if c.timer != nil {
		c.timer.Stop()
	}
	l := c.l
	l.mu.Lock()
	switch c.pool {
	case poolPending:
		if c.knownSlot {
			l.unknown(c, c.member)
		} else {
			l.pending--
			l.unsource(c)
		}
	case poolMember:
		l.dropMember(c.key)
	case poolStranger:
		l.strangers--
		l.unsource(c)
	}
	l.mu.Unlock()
	c.pool = poolClosed
}
