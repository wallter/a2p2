package peer

import (
	"context"
	"crypto/tls"
	"net"
	"net/netip"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/wire"
)

// tlsFor is the client side of a connection that only peer's key may answer.
func (c *PullClient) tlsFor(peer, proto string) *tls.Config {
	cfg := clientTLS(c.cert, func(raw [][]byte) error {
		got, err := certNode(raw)
		if err != nil {
			return err
		}
		if got != peer {
			return &OtherMachine{Want: peer, Got: got}
		}
		return nil
	})
	cfg.NextProtos = []string{proto}
	return cfg
}

// connect dials one address of peer, by the rules for addresses and within the
// budgets, and returns once both sides have proved their keys.
func (c *PullClient) connect(ctx context.Context, peer, network, addr string, cfg *tls.Config) (*tls.Conn, error) {
	raw, err := c.dial(ctx, peer, network, addr)
	if err != nil {
		return nil, err
	}
	tc := tls.Client(raw, cfg.Clone())
	hctx, cancel := context.WithTimeout(ctx, pullTLSTimeout)
	defer cancel()
	if err := dialLink(hctx, tc, c.id); err != nil {
		return nil, err
	}
	return tc, nil
}

func (c *PullClient) dial(ctx context.Context, peer, network, addr string) (net.Conn, error) {
	given, refused := c.book.Rule(peer, addr)
	if refused != "" {
		return nil, wire.ErrAddrRefused
	}
	_, perr := netip.ParseAddrPort(addr)
	name := perr != nil
	if name && !c.charge(peer) {
		return nil, wire.ErrDialBudget
	}
	targets, err := addrbook.DialTargets(ctx, addr, given, c.Resolve)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}
	var last error
	for i, t := range targets {
		free := (name && i == 0) || c.verified(peer, t)
		if !free && !c.charge(peer) {
			if last == nil {
				last = wire.ErrDialBudget
			}
			return nil, last
		}
		conn, err := dialer.DialContext(ctx, network, t)
		if err == nil {
			return conn, nil
		}
		last = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, last
}

func (c *PullClient) usable(addr string) bool {
	return validAddr(addr) && (c.Usable == nil || c.Usable(addr))
}

func (c *PullClient) dialled(peer, addr string) bool {
	if !c.usable(addr) {
		return false
	}
	_, refused := c.book.Rule(peer, addr)
	if refused != "" {
		c.book.Failed(peer, addr, time.Now())
		return false
	}
	return true
}

func (c *PullClient) charge(peer string) bool {
	if ok, _ := c.peerDials.take(peer); !ok {
		return false
	}
	if ok, _ := c.dials.take(""); !ok {
		c.peerDials.give(peer)
		return false
	}
	return true
}

func (c *PullClient) verified(peer, addr string) bool {
	for _, d := range c.book.Dial(peer) {
		if d.Addr == addr {
			return d.Good
		}
	}
	return false
}
