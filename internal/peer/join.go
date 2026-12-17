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
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

const pathJoinV3 = "/p/v3/join"

var (
	maxJoinV2Body int64 = node.MaxJoinRequestSize
	maxJoinV3Resp int64 = 12 << 20
)

type JoinHandler interface {
	Handle(ctx context.Context, key *core.PublicKey, source string, body []byte) node.JoinReply
}

type sourceLimit struct {
	mu            sync.Mutex
	now           func() time.Time
	addrs, groups *node.Recent[sourceUse]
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
	joinAdmits     = node.OpensPerMinute
	joinPolls      = 30
	joinReads      = 2 * (node.OpensPerMinute + 30)
	joinGroupShare = 4
)

func newSourceLimit() *sourceLimit {
	return &sourceLimit{now: time.Now, addrs: node.NewRecent[sourceUse](maxJoinSources),
		groups: node.NewRecent[sourceUse](maxJoinSources)}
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
	group := node.SourceGroup(src)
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
	return strangerRoute(j.Handle, maxJoinV2Body, func(body []byte) bool { return joinOp(body) == node.JoinPoll })
}

func strangerRoute(handle func(ctx context.Context, key *core.PublicKey, source string, body []byte) node.JoinReply,
	maxBody int64, poll func(body []byte) bool) http.Handler {
	lim := newSourceLimit()
	limited := func(w http.ResponseWriter, wait time.Duration) {
		w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": node.CodeRateLimited})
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
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": node.CodeTooLarge})
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": node.CodeTooLarge})
			} else {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": node.CodeBadRequest})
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

type JoinClient struct {
	id   *Identity
	cert tls.Certificate
	err  error

	Usable func(addr string) bool
}

var _ node.JoinTransport = (*JoinClient)(nil)

func NewJoinClient(id *Identity) *JoinClient {
	cert, err := id.linkCert()
	return &JoinClient{id: id, cert: cert, err: err}
}

func (c *JoinClient) Join(ctx context.Context, addrs []string, check func(string) error, body []byte) (node.JoinReply, error) {
	return c.post(ctx, pathJoinV3, addrs, check, body)
}

func (c *JoinClient) post(ctx context.Context, path string, addrs []string, check func(string) error, body []byte) (node.JoinReply, error) {
	if c.err != nil {
		return node.JoinReply{}, c.err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	lastErr := errors.New("peer: no usable address")
	for _, addr := range addrs {
		if !validAddr(addr) || c.Usable != nil && !c.Usable(addr) {
			continue
		}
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
		tr := &http.Transport{

			DialTLSContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				raw, err := dialer.DialContext(ctx, network, addr)
				if err != nil {
					return nil, err
				}
				tc := tls.Client(raw, cfg)
				hctx, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				if err := dialLink(hctx, tc, c.id); err != nil {
					return nil, err
				}
				return tc, nil
			},
			ResponseHeaderTimeout: requestTimeout,
			DisableKeepAlives:     true,
		}
		hc := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("peer: redirects are not followed")
		}}
		u := url.URL{Scheme: "https", Host: addr, Path: path}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
		if err != nil {
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := hc.Do(req)
		if checkErr != nil {
			if resp != nil {
				resp.Body.Close()
			}
			return node.JoinReply{}, checkErr
		}
		if err != nil {
			lastErr = err
			if ctx.Err() != nil {
				break
			}
			continue
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, maxJoinV3Resp+1))
		resp.Body.Close()
		tr.CloseIdleConnections()
		if err != nil {
			return node.JoinReply{}, err
		}
		if int64(len(b)) > maxJoinV3Resp {
			return node.JoinReply{}, errors.New("peer: join answer too large")
		}
		rp := node.JoinReply{Status: resp.StatusCode, Body: b}
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
			rp.RetryAfter = time.Duration(s) * time.Second
		}
		return rp, nil
	}
	return node.JoinReply{}, lastErr
}
