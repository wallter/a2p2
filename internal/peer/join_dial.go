package peer

import (
	"context"
	"crypto/tls"
	"net"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
)

const (
	maxJoinWins = 64
	joinStagger = 250 * time.Millisecond
)

func (c *JoinClient) getWin(key string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.wins == nil {
		return ""
	}
	if p := c.wins.Get(key); p != nil {
		return *p
	}
	return ""
}

func (c *JoinClient) setWin(key, addr string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.wins == nil {
		c.wins = addrbook.NewRecent[string](maxJoinWins)
	}
	*c.wins.Use(key) = addr
}

func (c *JoinClient) clearWin(key, addr string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.wins == nil {
		return
	}
	if p := c.wins.Get(key); p != nil && *p == addr {
		c.wins.Delete(key)
	}
}

type dialResult struct {
	addr     string
	conn     net.Conn
	checkErr error
	err      error
}

func (c *JoinClient) dialVerified(ctx context.Context, addr string, check func(string) error) (net.Conn, error, error) {
	var checkErr error
	cfg := clientTLS(c.cert, func(raw [][]byte) error {
		got, err := certNode(raw)
		if err != nil {
			return err
		}
		if err := check(got); err != nil {
			checkErr = err
			return err
		}
		return nil
	})
	dialer := &net.Dialer{Timeout: dialTimeout}
	raw, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, nil, err
	}
	tc := tls.Client(raw, cfg)
	hctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	if err := dialLink(hctx, tc, c.id); err != nil {
		return nil, checkErr, err
	}
	if err := ctx.Err(); err != nil {
		_ = tc.Close()
		return nil, nil, err
	}
	return tc, nil, nil
}

func (c *JoinClient) raceDial(ctx context.Context, addrs []string, check func(string) error) (win *dialResult, cleanup func() bool, wrongKeyErr, lastErr error) {
	raceCtx, raceCancel := context.WithCancel(ctx)
	results := make(chan dialResult, len(addrs))
	var wg sync.WaitGroup
	inFlight := 0
	launch := func(idx int) {
		addr := addrs[idx]
		inFlight++
		wg.Add(1)
		go func() {
			defer wg.Done()
			conn, checkErr, err := c.dialVerified(raceCtx, addr, check)
			results <- dialResult{addr: addr, conn: conn, checkErr: checkErr, err: err}
		}()
	}
	var cleanOnce sync.Once
	var extraProved bool
	cleanup = func() bool {
		cleanOnce.Do(func() {
			raceCancel()
			wg.Wait()
			close(results)
			for res := range results {
				if res.conn != nil {
					extraProved = true
					_ = res.conn.Close()
				}
			}
		})
		return extraProved
	}

	launch(0)
	next := 1
	var timer *time.Timer
	if next < len(addrs) {
		timer = time.NewTimer(joinStagger)
		defer timer.Stop()
	}

	for inFlight > 0 || next < len(addrs) {
		if next < len(addrs) {
			select {
			case res := <-results:
				inFlight--
				if res.conn != nil {
					raceCancel()
					return &res, cleanup, wrongKeyErr, lastErr
				}
				if res.checkErr != nil && wrongKeyErr == nil {
					wrongKeyErr = res.checkErr
				}
				if res.err != nil {
					lastErr = res.err
				}
				launch(next)
				next++
				if next < len(addrs) {
					timer.Reset(joinStagger)
				} else {
					timer.Stop()
				}
			case <-timer.C:
				launch(next)
				next++
				if next < len(addrs) {
					timer.Reset(joinStagger)
				}
			case <-ctx.Done():
				raceCancel()
				if lastErr == nil {
					lastErr = ctx.Err()
				}
				return nil, cleanup, wrongKeyErr, lastErr
			}
		} else {
			select {
			case res := <-results:
				inFlight--
				if res.conn != nil {
					raceCancel()
					return &res, cleanup, wrongKeyErr, lastErr
				}
				if res.checkErr != nil && wrongKeyErr == nil {
					wrongKeyErr = res.checkErr
				}
				if res.err != nil {
					lastErr = res.err
				}
			case <-ctx.Done():
				raceCancel()
				if lastErr == nil {
					lastErr = ctx.Err()
				}
				return nil, cleanup, wrongKeyErr, lastErr
			}
		}
	}
	raceCancel()
	return nil, cleanup, wrongKeyErr, lastErr
}
