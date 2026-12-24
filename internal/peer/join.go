package peer

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

const pathJoinV3 = "/p/v3/join"

var (
	maxJoinV2Body int64 = wire.MaxJoinRequestSize
	maxJoinV3Resp int64 = 12 << 20
)

type JoinHandler interface {
	Handle(ctx context.Context, key *core.PublicKey, source string, body []byte) wire.JoinReply
}

type sourceLimit struct {
	mu            sync.Mutex
	now           func() time.Time
	addrs, groups *addrbook.Recent[sourceUse]
}

type sourceUse struct {
	read, admit, poll []time.Time
}

const (
	joinRead = iota
	joinAdmit
	joinPoll
)

var (
	maxJoinSources = 4096
	joinAdmits     = wire.OpensPerMinute
	joinPolls      = 30
	joinReads      = 2 * (wire.OpensPerMinute + 30)
	joinGroupShare = 4
)

func newSourceLimit() *sourceLimit {
	return &sourceLimit{now: time.Now, addrs: addrbook.NewRecent[sourceUse](maxJoinSources),
		groups: addrbook.NewRecent[sourceUse](maxJoinSources)}
}

func (u *sourceUse) of(kind int) (*[]time.Time, int) {
	switch kind {
	case joinRead:
		return &u.read, joinReads
	case joinAdmit:
		return &u.admit, joinAdmits
	}
	return &u.poll, joinPolls
}

func (l *sourceLimit) take(src string, kind int) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	group := addrbook.SourceGroup(src)
	type level struct {
		ts   *[]time.Time
		most int
	}
	var levels []level
	if a, err := netip.ParseAddr(src); err == nil && a.WithZone("").Unmap().String() != group {
		ts, most := l.addrs.Use(a.WithZone("").Unmap().String()).of(kind)
		levels = append(levels, level{ts, most})
	}
	ts, most := l.groups.Use(group).of(kind)
	if len(levels) > 0 {
		most *= joinGroupShare
	}
	levels = append(levels, level{ts, most})
	var wait time.Duration
	for _, v := range levels {
		*v.ts = slices.DeleteFunc(*v.ts, func(t time.Time) bool { return !now.Before(t.Add(time.Minute)) })
		if len(*v.ts) >= v.most {
			wait = max(wait, (*v.ts)[len(*v.ts)-v.most].Add(time.Minute).Sub(now))
		}
	}
	if wait > 0 {
		return false, wait
	}
	for _, v := range levels {
		*v.ts = append(*v.ts, now)
	}
	return true, 0
}

func (l *sourceLimit) allow(src string, poll bool) (bool, time.Duration) {
	if poll {
		return l.take(src, joinPoll)
	}
	return l.take(src, joinAdmit)
}

func joinOp(body []byte) string {
	var q struct {
		Op string `json:"op"`
	}
	_ = json.Unmarshal(body, &q)
	return q.Op
}

func joinV3Route(j JoinHandler) http.Handler {
	return strangerRoute(j.Handle, maxJoinV2Body, func(body []byte) bool { return joinOp(body) == wire.JoinPoll })
}

func strangerRoute(handle func(ctx context.Context, key *core.PublicKey, source string, body []byte) wire.JoinReply,
	maxBody int64, poll func(body []byte) bool) http.Handler {
	lim := newSourceLimit()
	limited := func(w http.ResponseWriter, wait time.Duration) {
		w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": wire.CodeRateLimited})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		source, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			source = r.RemoteAddr
		}
		if ok, wait := lim.take(source, joinRead); !ok {
			limited(w, wait)
			return
		}
		if r.ContentLength > maxBody {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": wire.CodeTooLarge})
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": wire.CodeTooLarge})
			} else {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": wire.CodeBadRequest})
			}
			return
		}
		if ok, wait := lim.allow(source, poll(body)); !ok {
			limited(w, wait)
			return
		}

		rp := handle(r.Context(), requestKey(r), source, body)
		w.Header().Set("Content-Type", "application/json")
		if rp.RetryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int((rp.RetryAfter+time.Second-1)/time.Second)))
		}
		w.WriteHeader(rp.Status)
		_, _ = w.Write(rp.Body)
	})
}

const (
	maxJoinWins = 64
	joinStagger = 250 * time.Millisecond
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
