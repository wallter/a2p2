package peer

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/remote"
)

var (
	errNoAddr = errors.New("peer: no usable address")
	errClosed = errors.New("peer: networking is off here, or a2p2 is stopping")
)

func unreachable(why error) error { return fmt.Errorf("%w: %w", remote.ErrUnreachable, why) }

func statusError(code int) error {
	switch code {
	case http.StatusNotFound:
		return remote.ErrTooOld
	case http.StatusForbidden:
		return fmt.Errorf("%w: no shared room there", remote.ErrBusy)
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return remote.ErrBusy
	}
	return unreachable(fmt.Errorf("peer: status %d", code))
}

// Call sends q to computer over the link it holds here or else over a
// connection to one of its addresses, and never both. After ErrUnreachable the
// request may have been carried out all the same: only one with a Key may be
// sent again.
func (c *Control) Call(ctx context.Context, computer string, q remote.Request) (remote.Reply, error) {
	body, err := json.Marshal(q)
	if err != nil {
		return remote.Reply{Code: remote.CodeBadRequest, Error: err.Error()}, nil
	}
	if len(body) > remote.MaxRequest {
		return tooBigRequest, nil
	}
	if !core.ValidNode(computer) {
		return remote.Reply{}, unreachable(errors.New("peer: bad node id"))
	}
	if c.o.Member != nil && !c.o.Member(computer) {
		if l := c.linkTo(computer); l != nil {
			l.close()
		}
		return remote.Reply{}, unreachable(errors.New("peer: no shared room"))
	}
	callCtx, cancel := context.WithTimeout(ctx, c.lm.call)
	defer cancel()
	a, ok := c.turn(callCtx, computer)
	if !ok {
		return remote.Reply{}, remote.ErrBusy
	}
	defer c.leaveTurn(computer, a)
	l, err := c.reach(callCtx, computer, a)
	if err != nil {
		return remote.Reply{}, err
	}
	hr, err := http.NewRequestWithContext(callCtx, http.MethodPost, "http://a2p2"+pathControlV3, bytes.NewReader(body))
	if err != nil {
		l.cc.Release()
		return remote.Reply{}, unreachable(err)
	}
	hr.Header.Set("Content-Type", "application/json")
	resp, err := l.cc.RoundTrip(hr)
	if err != nil {
		if ctx.Err() == nil {
			l.close() // it answers nothing: the next call must not wait for it too
		}
		return remote.Reply{}, unreachable(err)
	}
	r, err := readReply(resp)
	if err != nil && callCtx.Err() == context.DeadlineExceeded {
		err = fmt.Errorf("%w: %w", remote.ErrSlow, err)
	}
	return r, err
}

// asking is the calls on their way to one computer.
type asking struct {
	users   int           // under Control.mu
	slots   chan struct{} // one for each call
	dialing chan struct{} // one: a single call dials, for all
	failed  time.Time     // when that last failed, and why; for the one that has dialing
	why     error
}

// turn waits until fewer than the allowed number of calls to computer are on their way.
func (c *Control) turn(ctx context.Context, computer string) (*asking, bool) {
	c.mu.Lock()
	a := c.asking[computer]
	if a == nil {
		a = &asking{slots: make(chan struct{}, c.lm.asked), dialing: make(chan struct{}, 1)}
		c.asking[computer] = a
	}
	a.users++
	c.mu.Unlock()
	select {
	case a.slots <- struct{}{}:
		return a, true
	case <-ctx.Done():
		c.dropTurn(computer, a)
		return nil, false
	}
}

func (c *Control) leaveTurn(computer string, a *asking) {
	<-a.slots
	c.dropTurn(computer, a)
}

func (c *Control) dropTurn(computer string, a *asking) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if a.users--; a.users == 0 {
		delete(c.asking, computer)
	}
}

// reach is a connection with a place for one call reserved.
func (c *Control) reach(ctx context.Context, computer string, a *asking) (*link, error) {
	began := time.Now()
	ready := func() *link {
		if l := c.linkTo(computer); l != nil && l.cc.Reserve() == nil {
			return l
		}
		return nil
	}
	if l := ready(); l != nil {
		return l, nil
	}
	select {
	case a.dialing <- struct{}{}:
		defer func() { <-a.dialing }()
	case <-ctx.Done():
		return nil, unreachable(ctx.Err())
	}
	if l := ready(); l != nil {
		return l, nil
	}
	if a.failed.After(began) {
		return nil, a.why
	}
	conn, err := c.dial(ctx, computer, "h2")
	if err == nil {
		if l := c.use(c.dialled, computer, conn, c.lm.idle); l != nil && l.cc.Reserve() == nil {
			return l, nil
		}
		err = unreachable(errors.New("peer: the connection ended at once"))
	}
	if ctx.Err() == nil { // else it is this caller that gave up
		a.failed, a.why = time.Now(), err
	}
	return nil, err
}

// dial connects to the first address of computer that answers with its key.
func (c *Control) dial(ctx context.Context, computer, proto string) (*tls.Conn, error) {
	if c.pc.err != nil {
		return nil, unreachable(c.pc.err)
	}
	if c.isClosed() {
		return nil, unreachable(errClosed)
	}
	last := errNoAddr
	for _, addr := range c.pc.book.Addrs(computer) {
		if ctx.Err() != nil {
			break
		}
		if !c.pc.dialled(computer, addr) {
			continue
		}
		conn, err := c.pc.connect(ctx, computer, "tcp", addr, c.pc.tlsFor(computer, proto))
		if err == nil {
			c.pc.book.Worked(computer, addr)
			return conn, nil
		}
		last = err
	}
	return nil, unreachable(last)
}

func readReply(resp *http.Response) (remote.Reply, error) {
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden {
		return remote.Reply{Code: remote.CodeNotAllowed, Error: "the other computer shares no room with this one"}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return remote.Reply{}, statusError(resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, remote.MaxReply+1))
	if err != nil {
		return remote.Reply{}, unreachable(err)
	}
	out, err := remote.DecodeReply(b)
	if err != nil {
		return remote.Reply{}, unreachable(err)
	}
	return out, nil
}
