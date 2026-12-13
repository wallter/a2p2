package peer

// limitConn: a proven connection's place in its pool, and the requests
// it serves.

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
	knownSlot bool // its pending slot is one of those kept for known member sources

	mu       sync.Mutex
	key      string          // set once, by enter: the node id proven
	proven   *core.PublicKey // set with key: the identity the session proof proved
	member   bool            // set with key: the rooms named key a member's
	pool     connPool
	revoked  bool        // a member's connection whose key is no longer a member: served as a stranger's
	timer    *time.Timer // a stranger's (or revoked member's) end of life; set and stopped under mu
	inflight int         // requests on it being served
}

// enter moves c out of the handshake into the pool of proven, the
// identity its session proof proved. A full pool refuses it, and so does
// a slot kept for known member sources when the key is not a member's
// (Close then gives the slot back).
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

// classify checks c's key against the rooms again, for a request on it,
// and says whether the request is a stranger's. A stranger's connection
// whose key has become a member moves to the members' pool if there is
// room; a member's connection whose key is no longer one is served as a
// stranger's from now on and ends within strangerLife.
func (c *limitConn) classify() bool {
	c.mu.Lock()
	key, pool := c.key, c.pool
	c.mu.Unlock()
	if pool != poolMember && pool != poolStranger {
		return true
	}
	member := c.l.member == nil || c.l.member(key) // outside the locks
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.pool == poolMember && !member && !c.revoked:
		c.revoked = true
		c.timer = time.AfterFunc(strangerLife, func() { _ = c.Close() })
	case c.pool == poolMember && member && c.revoked:
		// Removed and added back: a member's connection again, not cut.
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

// stranger says whether requests on c are served as a stranger's.
func (c *limitConn) stranger() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pool != poolMember || c.revoked
}

// begin counts a request on c. A stranger's connection serves one request
// at a time: on HTTP/2 it could otherwise start many before the first
// answer closes it. It reports false, counting nothing, for a request
// beyond that; end undoes a true.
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

// Close gives the connection's slot back, then closes the socket, so the
// slot is free by the time the other end sees the socket close.
func (c *limitConn) Close() error {
	c.release()
	return c.Conn.Close()
}

// release gives back c's slot, once.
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
