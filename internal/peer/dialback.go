package peer

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

const pathDialBackV3 = "/p/v3/dialback"

var (
	probeDialTimeout = 3 * time.Second
	probeTLSTimeout  = 5 * time.Second
)

type DialBackHandler interface {
	MayAsk(from string) *wire.PullError
	DialBack(ctx context.Context, from, source string, q *wire.DialBackRequest) (*wire.DialBackResponse, *wire.PullError)
}

func dialBackRoute(h DialBackHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from := requestNode(r)
		if perr := h.MayAsk(from); perr != nil {
			pullRefuse(w, perr)
			return
		}
		if r.ContentLength > wire.MaxDialBackBody {
			pullRefuse(w, &wire.PullError{Status: http.StatusRequestEntityTooLarge, Code: wire.CodeTooLarge})
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, wire.MaxDialBackBody))
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				pullRefuse(w, &wire.PullError{Status: http.StatusRequestEntityTooLarge, Code: wire.CodeTooLarge})
			} else {
				pullRefuse(w, &wire.PullError{Status: http.StatusBadRequest, Code: wire.CodeBadRequest, Detail: "body"})
			}
			return
		}
		q, perr := wire.DecodeDialBackRequest(body)
		if perr != nil {
			pullRefuse(w, perr)
			return
		}
		resp, perr := h.DialBack(r.Context(), from, r.RemoteAddr, q)
		if perr != nil {
			pullRefuse(w, perr)
			return
		}
		writeJSON(w, http.StatusOK, resp)
	})
}

func (c *PullClient) DialBack(ctx context.Context, peer string, addrs []string) (*wire.DialBackResponse, error) {
	if c.err != nil {
		return nil, c.err
	}
	if !core.ValidNode(peer) {
		return nil, errors.New("peer: bad node id")
	}
	payload, err := json.Marshal(wire.DialBackRequest{V: wire.PullVersion, Addrs: addrs})
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, wire.DialBackTimeout+pullTimeout)
	defer cancel()
	hc, release := c.acquire(peer)
	defer release()
	lastErr := errors.New("peer: no usable address")
	fam := ""
	if len(addrs) > 0 {
		fam = addrbook.Family(addrs[0])
	}
	for _, addr := range c.book.Addrs(peer) {
		if addrbook.Family(addr) != fam || !c.dialled(peer, addr) {
			continue
		}
		u := url.URL{Scheme: "https", Host: addr, Path: pathDialBackV3}
		hr, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(payload))
		if err != nil {
			continue
		}
		hr.Header.Set("Content-Type", "application/json")
		resp, err := hc.Do(hr)
		if err != nil {
			lastErr = err
			if ctx.Err() != nil {
				break
			}
			continue
		}
		c.book.Worked(peer, addr)
		return readDialBack(resp, addrs)
	}
	return nil, lastErr
}

func readDialBack(resp *http.Response, asked []string) (*wire.DialBackResponse, error) {
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, wire.MaxDialBackBody+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > wire.MaxDialBackBody {
		return nil, errors.New("peer: dial-back answer too large")
	}
	if resp.StatusCode == http.StatusOK {
		return wire.DecodeDialBackResponse(b, asked)
	}
	var retry time.Duration
	if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 && s <= 3600 {
		retry = time.Duration(s) * time.Second
	}
	return nil, wire.DecodePullError(resp.StatusCode, b, retry)
}

type Prober struct {
	id   *Identity
	cert tls.Certificate
	err  error

	Usable func(addr string) bool
}

var (
	_ wire.Prober     = (*Prober)(nil)
	_ wire.Handshaker = (*Prober)(nil)
)

func NewProber(id *Identity) *Prober {
	cert, err := id.linkCert()
	return &Prober{id: id, cert: cert, err: err}
}

func NewThrowawayProber() (*Prober, error) {
	key, err := core.GenerateKey()
	if err != nil {
		return nil, err
	}
	return NewProber(&Identity{Key: key}), nil
}

func (p *Prober) Probe(ctx context.Context, key, addr string) wire.AddrCheck {
	return p.probeWith(ctx, addr, keyCheck(key))
}

func keyCheck(key string) func(string) error {
	return func(got string) error {
		if got != key {
			return errWrongKey
		}
		return nil
	}
}

func (p *Prober) Handshake(ctx context.Context, addr, key string) bool {
	return p.probeWith(ctx, addr, keyCheck(key)).Result == wire.ProbeReached
}

var errWrongKey = errors.New("peer: certificate key mismatch")

func (p *Prober) ProbeWith(ctx context.Context, addr string, check func(node string) error) wire.AddrCheck {
	return p.probeWith(ctx, addr, check)
}

func (p *Prober) probeWith(ctx context.Context, addr string, check func(node string) error) wire.AddrCheck {
	out := wire.AddrCheck{Addr: addr}
	start := time.Now()
	done := func(result, detail string) wire.AddrCheck {
		out.Result, out.Detail, out.MS = result, detail, time.Since(start).Milliseconds()
		return out
	}
	if p.err != nil {
		return done(wire.ProbeUnreachable, p.err.Error())
	}
	if !validAddr(addr) {
		return done(wire.ProbeUnreachable, "not host:port")
	}
	if p.Usable != nil && !p.Usable(addr) {
		return done(wire.ProbeNotTried, "a unique-local address of another site, which cannot be routed from here")
	}
	dctx, cancel := context.WithTimeout(ctx, probeDialTimeout)
	raw, err := (&net.Dialer{}).DialContext(dctx, "tcp", addr)
	cancel()
	if err != nil {
		switch {
		case isRefused(err):
			return done(wire.ProbeRefused, "connection refused: nothing listens there")
		case isTimeout(err):
			return done(wire.ProbeTimeout, fmt.Sprintf("no TCP answer within %s", probeDialTimeout))
		}
		if host, _, herr := net.SplitHostPort(addr); herr == nil && noRouteOnLink(err, host, attachedNets(), time.Since(start)) {
			out.OnLink = true
		}
		return done(wire.ProbeUnreachable, dialText(err))
	}
	defer raw.Close()
	var got string
	var checkErr error
	var icpt *Intercepted

	cfg := clientTLS(p.cert, func(rawCerts [][]byte) error {
		n, err := certNode(rawCerts)
		if err != nil {
			errors.As(err, &icpt)
			return err
		}
		got = n
		if check != nil {
			checkErr = check(n)
		}
		return checkErr
	})
	cfg.NextProtos = []string{"h2"}
	tc := tls.Client(raw, cfg)
	hctx, cancel := context.WithTimeout(ctx, probeTLSTimeout)
	err = tc.HandshakeContext(hctx)
	if err == nil && checkErr == nil {

		if herr := clientHello(hctx, tc, p.id); herr != nil {
			err = fmt.Errorf("no session proof: %w", herr)
		}
	}
	cancel()
	out.Node = got
	switch {
	case checkErr != nil:
		return done(wire.ProbeWrongKey, "certificate key mismatch: the certificate offered there names key "+
			core.ShortNode(got)+" (not proven to be held)")
	case icpt != nil:
		out.Issuer = icpt.Issuer
		return done(wire.ProbeIntercepted, wire.InterceptedDetail(icpt.Issuer))
	case err != nil && got != "":
		return done(wire.ProbeNotA2P2, "handshake failed: "+err.Error())
	case err != nil && isTimeout(err):
		return done(wire.ProbeTimeout, fmt.Sprintf("TCP connected, but no TLS answer within %s", probeTLSTimeout))
	case err != nil:
		return done(wire.ProbeNotA2P2, "TCP connected, but it is not an a2p2 machine: "+err.Error())
	}
	_ = tc.Close()
	return done(wire.ProbeReached, "")
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) ||
		errors.As(err, &ne) && ne.Timeout()
}

func dialText(err error) string {
	var oe *net.OpError
	if errors.As(err, &oe) && oe.Err != nil {
		return oe.Err.Error()
	}
	return err.Error()
}
