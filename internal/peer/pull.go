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

	cfg := c.tlsFor(peer, "h2")
	protos := new(http.Protocols)
	protos.SetHTTP2(true)
	dialTLS := func(ctx context.Context, network, addr string) (net.Conn, error) {
		tc, err := c.connect(ctx, peer, network, addr, cfg)
		if err != nil {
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
		hr.Header.Set("Date", time.Now().UTC().Format(http.TimeFormat))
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
		r, err := wire.DecodePullResponse(b)
		if err == nil {
			r.Date = dateOf(resp.Header)
		}
		return r, err
	}
	return nil, wire.DecodePullError(resp.StatusCode, b, retry)
}

// dateOf is what the other machine's clock showed, to the second.
func dateOf(h http.Header) time.Time {
	t, err := http.ParseTime(h.Get("Date"))
	if err != nil {
		return time.Time{}
	}
	return t
}
