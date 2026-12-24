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
	"strconv"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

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
