package peer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

const (
	pathSecretV3         = "/p/v3/secret/"
	headerSecretRemain   = "A2P2-Secret-Remaining-Ms"
	secretDeadline       = 10 * time.Second
	secretMaxRemainingMs = math.MaxInt64 / int64(time.Millisecond)
)

type SecretHandler interface {
	ServeSecretGet(ctx context.Context, from, room, msg, id string) ([]byte, time.Duration, error)
	ServeSecretPut(ctx context.Context, from, room, msg, id string, data []byte, remaining time.Duration) error
}

func isSecretRoute(p string) bool { return strings.HasPrefix(p, pathSecretV3) }

func secretRoute(h SecretHandler) http.Handler {
	lims := newLimiters()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from := requestNode(r)
		if !lims.of(strangerRequest(r)).allow(from) {
			pullRefuse(w, &wire.PullError{Status: http.StatusTooManyRequests, Code: wire.CodeRateLimited, RetryAfter: time.Second})
			return
		}
		room, msg, id, ok := secretPath(r.URL.Path)
		rc := http.NewResponseController(w)
		_ = rc.SetWriteDeadline(time.Now().Add(secretDeadline))
		_ = rc.SetReadDeadline(time.Now().Add(secretDeadline))
		switch r.Method {
		case http.MethodGet:
			if !ok {
				pullRefuse(w, wire.ErrNotHeldFile)
				return
			}
			data, remaining, err := h.ServeSecretGet(r.Context(), from, room, msg, id)
			if err != nil {
				refuseFile(w, err)
				return
			}
			defer clear(data)
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set(headerSecretRemain, strconv.FormatInt(ceilMs(remaining), 10))
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			_, _ = w.Write(data)
		case http.MethodPut:
			ms, err := strconv.ParseInt(r.Header.Get(headerSecretRemain), 10, 64)
			if !ok || err != nil || ms < 1 || ms > secretMaxRemainingMs || r.ContentLength < 1 || r.ContentLength > wire.SecretMaxBytes {
				pullRefuse(w, wire.ErrNotHeldFile)
				return
			}
			data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, r.ContentLength))
			defer clear(data)
			if err != nil || int64(len(data)) != r.ContentLength {
				pullRefuse(w, wire.ErrNotHeldFile)
				return
			}
			if err := h.ServeSecretPut(r.Context(), from, room, msg, id, data, time.Duration(ms)*time.Millisecond); err != nil {
				refuseFile(w, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.Header().Set("Allow", "GET, PUT")
			pullRefuse(w, &wire.PullError{Status: http.StatusMethodNotAllowed, Code: wire.CodeBadRequest})
		}
	})
}

func ceilMs(d time.Duration) int64 {
	return (int64(d) + int64(time.Millisecond) - 1) / int64(time.Millisecond)
}

func secretPath(p string) (room, msg, id string, ok bool) {
	rest, found := strings.CutPrefix(p, pathSecretV3)
	if !found {
		return "", "", "", false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 3 || !core.ValidRoom(parts[0]) || len(parts[1]) != core.IDHexLen || !core.IsLowerHex(parts[1]) || !core.ValidSecretID(parts[2]) {
		return "", "", "", false
	}
	return parts[0], parts[1], parts[2], true
}

type SecretClient struct {
	fc *FileClient
}

var _ wire.SecretTransport = (*SecretClient)(nil)

func NewSecretClient(pc *PullClient) *SecretClient { return &SecretClient{fc: NewFileClient(pc)} }

func withoutURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("peer: secret %s: %w", ue.Op, ue.Err)
	}
	return err
}

func secretPathOf(room, msg, id string) string { return pathSecretV3 + room + "/" + msg + "/" + id }

func (c *SecretClient) GetSecret(ctx context.Context, peer, room, msg, id string) ([]byte, time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, secretDeadline)
	defer cancel()
	resp, release, err := c.fc.do(ctx, peer, http.MethodGet, secretPathOf(room, msg, id), http.Header{}, nil, 0)
	if err != nil {
		return nil, 0, withoutURL(err)
	}
	defer func() {
		resp.Body.Close()
		release()
	}()
	if resp.StatusCode != http.StatusOK {
		return nil, 0, secretStatus(resp)
	}
	ms, err := strconv.ParseInt(resp.Header.Get(headerSecretRemain), 10, 64)
	if err != nil || ms < 1 || ms > secretMaxRemainingMs {
		return nil, 0, errors.New("peer: bad secret lifetime")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, wire.SecretMaxBytes+1))
	if err != nil || len(data) == 0 || len(data) > wire.SecretMaxBytes {
		clear(data)
		return nil, 0, errors.New("peer: bad secret body")
	}
	return data, time.Duration(ms) * time.Millisecond, nil
}

func (c *SecretClient) PutSecret(ctx context.Context, peer, room, msg, id string, data []byte, remaining time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, secretDeadline)
	defer cancel()
	hdr := http.Header{}
	hdr.Set("Content-Type", "application/octet-stream")
	hdr.Set(headerSecretRemain, strconv.FormatInt(ceilMs(remaining), 10))
	resp, release, err := c.fc.doOn(ctx, peer, http.MethodPut, secretPathOf(room, msg, id), hdr,
		func() io.Reader { return newWipedBody(data) }, int64(len(data)), true)
	if err != nil {
		return withoutURL(err)
	}
	defer func() {
		resp.Body.Close()
		release()
	}()
	if resp.StatusCode == http.StatusNoContent {
		return nil
	}
	return secretStatus(resp)
}

type wipedBody struct {
	mu  sync.Mutex
	buf []byte
	off int
}

func newWipedBody(data []byte) *wipedBody {
	return &wipedBody{buf: bytes.Clone(data)}
}

func (b *wipedBody) Read(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.buf == nil || b.off >= len(b.buf) {
		return 0, io.EOF
	}
	n := copy(p, b.buf[b.off:])
	b.off += n
	return n, nil
}

func (b *wipedBody) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.buf != nil {
		clear(b.buf)
		b.buf = nil
	}
	return nil
}

func secretStatus(resp *http.Response) error {
	switch resp.StatusCode {
	case http.StatusNotFound:
		return wire.ErrSecretNotHeld
	case http.StatusForbidden:
		return wire.ErrSecretNotMember
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return &wire.SecretRetryError{After: retryAfter(resp)}
	}
	return errors.New("peer: unexpected secret status " + strconv.Itoa(resp.StatusCode))
}
