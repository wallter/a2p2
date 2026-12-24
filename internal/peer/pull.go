package peer

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

const pathPullV3 = "/p/v3/pull"

var (
	maxPullBody     int64 = wire.MaxRequestBytes
	maxPullResp     int64 = wire.MaxResponseBytes
	pullTimeout           = 30 * time.Second
	pullSlack             = 30 * time.Second
	pullRatePerSec        = 20.0
	pullRateBurst         = 40.0
	pullConcurrent        = 4
	pullTLSTimeout        = 5 * time.Second
	pullIdleTimeout       = 120 * time.Second
	pullPingSend          = 10 * time.Second
	pullPingTimeout       = 5 * time.Second

	pullDialRate      = 2.0
	pullDialBurst     = 8.0
	pullPeerDialRate  = 0.5
	pullPeerDialBurst = 4.0
)

type PullHandler interface {
	Serve(ctx context.Context, from string, q *wire.PullRequest) (*wire.PullResponse, error)
}

type pullServer struct {
	h PullHandler

	lim, strangers *pullLimiter

	closing context.Context
	mu      sync.Mutex

	busy map[string]int

	noted map[string]time.Time
	now   func() time.Time
}

const refusalLogEvery = time.Hour

const maxNoted = 1024

func (s *pullServer) noteRefused(from string) {
	now := time.Now
	if s.now != nil {
		now = s.now
	}
	s.mu.Lock()
	if s.noted == nil {
		s.noted = map[string]time.Time{}
	}
	last, seen := s.noted[from]
	t := now()
	if seen && t.Sub(last) < refusalLogEvery {
		s.mu.Unlock()
		return
	}
	if !seen && len(s.noted) >= maxNoted {
		for k, v := range s.noted {
			if t.Sub(v) >= refusalLogEvery {
				delete(s.noted, k)
			}
		}
		if len(s.noted) >= maxNoted {
			s.mu.Unlock()
			return
		}
	}
	s.noted[from] = t
	s.mu.Unlock()
	slog.Info("pull refused: not a member of the room asked for", "peer", from[:min(len(from), 12)])
}

func newPullServer(closing context.Context, h PullHandler) *pullServer {
	return &pullServer{h: h, lim: newPullLimiter(pullRatePerSec, pullRateBurst),
		strangers: newPullLimiter(pullRatePerSec, pullRateBurst), closing: closing, busy: map[string]int{}}
}

func (s *pullServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	from := requestNode(r)

	if r.ContentLength > maxPullBody {
		pullRefuse(w, &wire.PullError{Status: http.StatusRequestEntityTooLarge, Code: wire.CodeTooLarge})
		return
	}
	lim := s.lim
	if strangerRequest(r) {
		lim = s.strangers
	}
	if ok, wait := lim.take(from); !ok {
		pullRefuse(w, &wire.PullError{Status: http.StatusTooManyRequests, Code: wire.CodeRateLimited, RetryAfter: wait})
		return
	}

	if !s.enter(from) {
		pullRefuse(w, &wire.PullError{Status: http.StatusTooManyRequests, Code: wire.CodeRateLimited,
			Detail: "concurrent", RetryAfter: time.Second})
		return
	}
	var once sync.Once
	leave := func() { once.Do(func() { s.leave(from) }) }
	defer leave()

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPullBody))
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			pullRefuse(w, &wire.PullError{Status: http.StatusRequestEntityTooLarge, Code: wire.CodeTooLarge})
		} else {
			pullRefuse(w, &wire.PullError{Status: http.StatusBadRequest, Code: wire.CodeBadRequest, Detail: "body"})
		}
		return
	}
	q, perr := wire.DecodePullRequest(body)
	if perr != nil {
		pullRefuse(w, perr)
		return
	}

	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Duration(q.WaitMS)*time.Millisecond + pullSlack)); err != nil {
		pullRefuse(w, &wire.PullError{Status: http.StatusServiceUnavailable, Code: wire.CodeUnavailable})
		return
	}
	ctx, cancel := context.WithCancel(wire.WithHoldNotice(r.Context(), leave))
	defer cancel()
	defer context.AfterFunc(s.closing, cancel)()

	resp, err := s.h.Serve(wire.WithSource(ctx, r.RemoteAddr), from, q)

	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		var pe *wire.PullError
		switch {
		case errors.As(err, &pe):
			if pe.Code == wire.CodeNotMember {
				s.noteRefused(from)
			}
		case s.closing.Err() != nil:
			pe = &wire.PullError{Status: http.StatusServiceUnavailable, Code: wire.CodeUnavailable, Detail: "closing"}
		default:
			pe = &wire.PullError{Status: http.StatusServiceUnavailable, Code: wire.CodeUnavailable}
		}
		pullRefuse(w, pe)
		return
	}
	b, err := json.Marshal(resp)
	if err != nil || int64(len(b)) > maxPullResp {
		pullRefuse(w, &wire.PullError{Status: http.StatusServiceUnavailable, Code: wire.CodeUnavailable})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
}

func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (s *pullServer) enter(from string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[from] >= pullConcurrent {
		return false
	}
	s.busy[from]++
	return true
}

func (s *pullServer) leave(from string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[from]--; s.busy[from] <= 0 {
		delete(s.busy, from)
	}
}

func pullRefuse(w http.ResponseWriter, e *wire.PullError) {
	w.Header().Set("Content-Type", "application/json")
	if e.Status == http.StatusTooManyRequests || e.Status == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", strconv.Itoa(retrySeconds(e.RetryAfter)))
	}
	w.WriteHeader(e.Status)
	_, _ = w.Write(wire.PullErrorBody(e))
}

func retrySeconds(d time.Duration) int {
	return max(1, int(math.Ceil(d.Seconds())))
}

type pullLimiter struct {
	mu          sync.Mutex
	now         func() time.Time
	rate, burst float64
	m           map[string]*bucket
}

func newPullLimiter(rate, burst float64) *pullLimiter {
	return &pullLimiter{now: time.Now, rate: rate, burst: burst, m: map[string]*bucket{}}
}

func (l *pullLimiter) take(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b := l.m[key]
	if b == nil {
		if len(l.m) >= rateMaxKeys {
			for k, o := range l.m {
				if o.tokens+now.Sub(o.last).Seconds()*l.rate >= l.burst {
					delete(l.m, k)
				}
			}
		}
		if len(l.m) >= rateMaxKeys {
			return false, time.Second
		}
		b = &bucket{tokens: l.burst, last: now}
		l.m[key] = b
	}
	b.tokens = min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.rate)
	b.last = now
	if b.tokens < 1 {
		return false, time.Duration((1 - b.tokens) / l.rate * float64(time.Second))
	}
	b.tokens--
	return true, 0
}

func (l *pullLimiter) give(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if b := l.m[key]; b != nil {
		b.tokens = min(l.burst, b.tokens+1)
	}
}

type PullClient struct {
	id    *Identity
	cert  tls.Certificate
	err   error
	book  *addrbook.Book
	dials *pullLimiter

	peerDials *pullLimiter

	Usable func(addr string) bool

	Resolve addrbook.Resolver

	path string

	mu      sync.Mutex
	clients map[string]*http.Client
	uses    map[*http.Client]*clientUse
}

var _ wire.PullTransport = (*PullClient)(nil)

func NewPullClient(id *Identity, book *addrbook.Book) *PullClient {
	cert, err := id.linkCert()
	return &PullClient{path: pathPullV3, id: id, cert: cert, err: err, book: book, dials: newPullLimiter(pullDialRate, pullDialBurst),
		peerDials: newPullLimiter(pullPeerDialRate, pullPeerDialBurst), clients: map[string]*http.Client{}, uses: map[*http.Client]*clientUse{}}
}

type clientUse struct {
	active  int
	retired bool
}

func (c *PullClient) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, hc := range c.clients {
		hc.CloseIdleConnections()
	}
	for hc, u := range c.uses {
		u.retired = true
		hc.CloseIdleConnections()
	}
}

func (c *PullClient) acquire(peer string) (*http.Client, func()) {
	hc := c.client(peer)
	c.mu.Lock()
	u := c.uses[hc]
	if u == nil {
		u = &clientUse{}
		c.uses[hc] = u
	}
	u.active++
	c.mu.Unlock()
	var once sync.Once
	return hc, func() {
		once.Do(func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			u.active--
			gone := u.retired || c.clients[peer] != hc
			if gone {
				hc.CloseIdleConnections()
			}
			if u.active == 0 {
				delete(c.uses, hc)
			}
		})
	}
}

var errRedirect = errors.New("peer: redirects are not followed")

func markDoError(err error) error {
	if errors.Is(err, errRedirect) {
		return err
	}
	return wire.AsTransport(err)
}

func (c *PullClient) ResetPeers() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, hc := range c.clients {
		hc.CloseIdleConnections()
		c.retire(hc)
		delete(c.clients, k)
	}
}

func (c *PullClient) retire(hc *http.Client) {
	if u := c.uses[hc]; u != nil {
		u.retired = true
	}
}

func (c *PullClient) client(peer string) *http.Client {
	c.mu.Lock()
	defer c.mu.Unlock()
	if hc := c.clients[peer]; hc != nil {
		return hc
	}
	if len(c.clients) >= maxClients {
		for k, hc := range c.clients {
			hc.CloseIdleConnections()
			c.retire(hc)
			delete(c.clients, k)
			break
		}
	}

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
	cfg.NextProtos = []string{"h2"}
	protos := new(http.Protocols)
	protos.SetHTTP2(true)
	dialer := &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {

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
	dialTLS := func(ctx context.Context, network, addr string) (net.Conn, error) {
		raw, err := dial(ctx, network, addr)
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
	hc := &http.Client{
		Transport: &http.Transport{
			DialTLSContext:  dialTLS,
			TLSClientConfig: cfg,
			IdleConnTimeout: pullIdleTimeout,
			Protocols:       protos,
			HTTP2:           &http.HTTP2Config{SendPingTimeout: pullPingSend, PingTimeout: pullPingTimeout},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errRedirect
		},
	}
	c.clients[peer] = hc
	return hc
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

func (c *PullClient) Pull(ctx context.Context, peer string, req *wire.PullRequest) (*wire.PullResponse, error) {
	caller := ctx
	if c.err != nil {
		return nil, c.err
	}
	if !core.ValidNode(peer) {
		return nil, errors.New("peer: bad node id")
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if int64(len(payload)) > maxPullBody {
		return nil, &wire.PullError{Status: http.StatusRequestEntityTooLarge, Code: wire.CodeTooLarge, Detail: "not sent"}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(req.WaitMS)*time.Millisecond+pullTimeout)
	defer cancel()
	hc, release := c.acquire(peer)
	defer release()
	errNoAddr := errors.New("peer: no usable address")
	lastErr := errNoAddr
	refused, tried := false, false
	for _, addr := range c.book.Addrs(peer) {
		if !c.dialled(peer, addr) {
			if _, why := c.book.Rule(peer, addr); why != "" {
				refused = true
			}
			continue
		}

		if tried {
			if err := wire.PullAttempt(ctx); err != nil {
				return nil, errors.Join(lastErr, err)
			}
		}
		tried = true
		u := url.URL{Scheme: "https", Host: addr, Path: c.path}
		hr, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(payload))
		if err != nil {
			continue
		}
		hr.Header.Set("Content-Type", "application/json")
		resp, err := hc.Do(hr)
		if err != nil {
			var icpt *Intercepted
			var other *OtherMachine
			switch {
			case errors.As(err, &icpt):
				c.book.Mismatch(peer, addr, addrbook.MismatchForeign, icpt.Issuer, time.Now())
			case errors.As(err, &other):
				c.book.Mismatch(peer, addr, addrbook.MismatchOtherMachine, "", time.Now())
			}
			err = markDoError(err)
			lastErr = err
			if caller.Err() != nil {
				break
			}
			if !errors.Is(err, wire.ErrDialBudget) {
				c.book.Failed(peer, addr, time.Now())
			}
			if ctx.Err() != nil {
				break
			}
			continue
		}
		c.book.Worked(peer, addr)
		if resp.StatusCode == http.StatusNotFound {
			c.book.OtherVersion(peer)
		}
		return readPull(resp)
	}
	if refused && lastErr == errNoAddr {
		return nil, wire.ErrAddrRefused
	}
	return nil, lastErr
}

func readPull(resp *http.Response) (*wire.PullResponse, error) {
	defer resp.Body.Close()
	var retry time.Duration
	if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 && s <= 3600 {
		retry = time.Duration(s) * time.Second
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxPullResp+1))
	if err != nil {
		if resp.StatusCode != http.StatusOK {
			return nil, wire.DecodePullError(resp.StatusCode, nil, retry)
		}
		return nil, wire.AsTransport(err)
	}
	if int64(len(b)) > maxPullResp {
		return nil, errors.New("peer: pull response too large")
	}
	if resp.StatusCode == http.StatusOK {
		return wire.DecodePullResponse(b)
	}
	return nil, wire.DecodePullError(resp.StatusCode, b, retry)
}
