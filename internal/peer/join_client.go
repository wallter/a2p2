package peer

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/wire"
)

var errJoinRespTooLarge = errors.New("peer: join answer too large")

type JoinClient struct {
	id   *Identity
	cert tls.Certificate
	err  error

	Usable func(addr string) bool

	mu   sync.Mutex
	wins *addrbook.Recent[string]
}

var _ wire.JoinTransport = (*JoinClient)(nil)

func NewJoinClient(id *Identity) *JoinClient {
	cert, err := id.linkCert()
	return &JoinClient{id: id, cert: cert, err: err, wins: addrbook.NewRecent[string](maxJoinWins)}
}

func (c *JoinClient) Join(ctx context.Context, addrs []string, check func(string) error, body []byte) (wire.JoinReply, error) {
	return c.post(ctx, pathJoinV3, addrs, check, body)
}

func (c *JoinClient) postOnConn(ctx context.Context, addr string, conn net.Conn, path string, body []byte) (wire.JoinReply, error) {
	var used atomic.Bool
	tr := &http.Transport{
		DialTLSContext: func(context.Context, string, string) (net.Conn, error) {
			if !used.CompareAndSwap(false, true) {
				return nil, errors.New("peer: single-use join connection already spent")
			}
			return conn, nil
		},
		ResponseHeaderTimeout: requestTimeout,
		DisableKeepAlives:     true,
	}
	defer func() {
		tr.CloseIdleConnections()
		if !used.Load() {
			_ = conn.Close()
		}
	}()
	hc := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error {
		return errors.New("peer: redirects are not followed")
	}}
	u := url.URL{Scheme: "https", Host: addr, Path: path}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return wire.JoinReply{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return wire.JoinReply{}, err
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxJoinV3Resp+1))
	resp.Body.Close()
	if err != nil {
		return wire.JoinReply{}, err
	}
	if int64(len(b)) > maxJoinV3Resp {
		return wire.JoinReply{}, errJoinRespTooLarge
	}
	rp := wire.JoinReply{Status: resp.StatusCode, Body: b}
	if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
		rp.RetryAfter = time.Duration(s) * time.Second
	}
	return rp, nil
}

func (c *JoinClient) post(parent context.Context, path string, addrs []string, check func(string) error, body []byte) (wire.JoinReply, error) {
	if c.err != nil {
		return wire.JoinReply{}, c.err
	}
	candidates := make([]string, 0, len(addrs))
	for _, addr := range addrs {
		if !validAddr(addr) || c.Usable != nil && !c.Usable(addr) {
			continue
		}
		candidates = append(candidates, addr)
	}
	if len(candidates) == 0 {
		return wire.JoinReply{}, errors.New("peer: no usable address")
	}
	if err := parent.Err(); err != nil {
		return wire.JoinReply{}, err
	}

	key := strings.Join(candidates, "\x00")
	if w := c.getWin(key); w != "" {
		if i := slices.Index(candidates, w); i > 0 {
			copy(candidates[1:i+1], candidates[0:i])
			candidates[0] = w
		}
	}

	// Serialize caller check callbacks so concurrent handshakes cannot race on caller-captured state.
	var checkMu sync.Mutex
	safeCheck := func(got string) error {
		checkMu.Lock()
		defer checkMu.Unlock()
		return check(got)
	}

	ctx, cancel := context.WithTimeout(parent, requestTimeout)
	defer cancel()

	var provedRightKey bool
	var wrongKeyErr, httpErr error
	lastErr := errors.New("peer: no usable address")
	remaining := candidates

	for len(remaining) > 0 && ctx.Err() == nil {
		win, cleanup, raceWrongKey, raceErr := c.raceDial(ctx, remaining, safeCheck)
		if raceWrongKey != nil && wrongKeyErr == nil {
			wrongKeyErr = raceWrongKey
		}
		if raceErr != nil {
			lastErr = raceErr
		}
		if win == nil {
			if cleanup() {
				provedRightKey = true
			}
			break
		}
		provedRightKey = true
		reqCtx := ctx
		var reqCancel context.CancelFunc
		if len(remaining) > 1 {
			if dl, ok := ctx.Deadline(); ok {
				left := time.Until(dl)
				if budget := max(5*time.Second, left/2); budget < left {
					reqCtx, reqCancel = context.WithTimeout(ctx, budget)
				}
			}
		}
		rp, err := c.postOnConn(reqCtx, win.addr, win.conn, path, body)
		if reqCancel != nil {
			reqCancel()
		}
		cleanup()
		if err == nil {
			c.setWin(key, win.addr)
			return rp, nil
		}
		c.clearWin(key, win.addr)
		if errors.Is(err, errJoinRespTooLarge) {
			return wire.JoinReply{}, err
		}
		httpErr = err
		lastErr = err
		remaining = slices.DeleteFunc(remaining, func(a string) bool { return a == win.addr })
	}
	if err := parent.Err(); err != nil {
		return wire.JoinReply{}, err
	}
	if provedRightKey && httpErr != nil {
		return wire.JoinReply{}, httpErr
	}
	if !provedRightKey && wrongKeyErr != nil {
		return wire.JoinReply{}, wrongKeyErr
	}
	return wire.JoinReply{}, lastErr
}
