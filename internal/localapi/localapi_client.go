package localapi

// Client talks to a daemon over its Unix socket: the key, the calls, and
// the failures they report.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"

	"github.com/wallter/a2p2/internal/node"
)

// Client talks to a daemon over its Unix socket.
type Client struct {
	hc  *http.Client
	key func() string
}

// KeyHeader carries the local key, on Windows: the daemon writes a fresh
// key into its home at each start and refuses a request without it.
const KeyHeader = "A2P2-Local-Key"

// WithKey makes c present key() on every call, when it is not empty.
func (c *Client) WithKey(key func() string) *Client {
	c.key = key
	return c
}

// withKey sets the local key's header on hr, when c has one.
func (c *Client) withKey(hr *http.Request) {
	if c.key != nil {
		if k := c.key(); k != "" {
			hr.Header.Set(KeyHeader, k)
		}
	}
}

// NewClient returns a client for the daemon listening on sock.
func NewClient(sock string) *Client {
	return &Client{hc: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		},
	}}}
}

// Error is a failure reported by the daemon. User is true when the caller
// asked for something invalid (as opposed to the daemon breaking). Code is
// one of node.ErrorCodes and Retryable whether the same call may succeed
// later; a daemon that sent no code gets invalid_request for a 400 and
// internal otherwise.
type Error struct {
	Msg       string
	User      bool
	Code      string
	Retryable bool
	// Unknown: the daemon has no such call; it is older than this program.
	Unknown bool
	// Cause, when set, is the error this one stands for (errors.Is sees it).
	Cause error
}

func (e *Error) Error() string { return e.Msg }

func (e *Error) Unwrap() error { return e.Cause }

// Refusal is how a client reports a failed call: the sentence, its code and
// whether retrying can help. An error that is not an *Error means the
// daemon was not reached (unavailable, retryable).
type Refusal struct {
	Error     string `json:"error"`
	Code      string `json:"code"`
	Retryable bool   `json:"retryable"`
}

// RefusalOf describes err as a Refusal.
func RefusalOf(err error) Refusal {
	var e *Error
	if errors.As(err, &e) {
		return Refusal{e.Msg, e.Code, e.Retryable}
	}
	return Refusal{"the a2p2 daemon is unavailable: " + err.Error(), node.ErrorUnavailable, true}
}

// BriefStatus asks only for the local IDs and supported features.
func (c *Client) BriefStatus(ctx context.Context) (BriefStatus, error) {
	var st BriefStatus
	err := c.Call(ctx, "status", StatusReq{Brief: true}, &st)
	return st, err
}

// Call invokes POST /v2/<name> (Prefix + name). req may be nil; resp may
// be nil. A daemon of another API version is refused with VersionText
// (IsVersion).
func (c *Client) Call(ctx context.Context, name string, req, resp any) error {
	_, err := c.CallRaw(ctx, name, req, resp)
	return err
}

// CallRaw is Call that also returns the response body as received, for
// --json, which prints it unchanged.
func (c *Client) CallRaw(ctx context.Context, name string, req, resp any) ([]byte, error) {
	// Older daemons can silently drop incomplete options. Check typed
	// sends before encoding or contacting any version.
	if name == "send" {
		r, ok := req.(SendReq)
		if ptr, isPtr := req.(*SendReq); isPtr && ptr != nil {
			r, ok = *ptr, true
		}
		if ok {
			if err := r.checkOptions(); err != nil {
				return nil, &Error{User: true, Code: node.ErrorInvalid, Msg: err.Error()}
			}
		}
	}
	var body bytes.Buffer
	if req != nil {
		if err := json.NewEncoder(&body).Encode(req); err != nil {
			return nil, err
		}
	}
	path := Prefix + name
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://a2p2"+path, &body)
	if err != nil {
		return nil, err
	}
	c.withKey(hr)
	res, err := c.hc.Do(hr)
	if err != nil {
		return nil, fmt.Errorf("a2p2 daemon not reachable: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		var ae apiError
		_ = json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&ae)
		if ae.Error == "" {
			ae.Error = res.Status
		}
		if ae.Code == node.ErrorVersion || (ae.Code == "" && res.StatusCode == http.StatusNotFound) {
			// A daemon of a later API version says so; one of API 1 has
			// no such route and answers its mux's plain 404.
			return nil, c.versionError(ctx)
		}
		// Older daemons answer with a plain HTTP 503 between runs.
		if ae.Code == "" && res.StatusCode == http.StatusServiceUnavailable {
			ae.Code, ae.Retryable = node.ErrorUnavailable, true
		}
		if ae.Code == "" {
			ae.Code, ae.Retryable = node.ErrorInternal, node.Retryable(node.ErrorInternal)
		}
		return nil, &Error{Msg: ae.Error, User: res.StatusCode == http.StatusBadRequest, Code: ae.Code, Retryable: ae.Retryable,
			Unknown: res.StatusCode == http.StatusNotFound}
	}
	raw, err := readReply(res.Body, res.ContentLength, 64<<20)
	if err != nil || resp == nil {
		return raw, err
	}
	return raw, json.Unmarshal(raw, resp)
}

// readReply allocates once for an HTTP body of known length. Older
// daemons can stream a chunked reply. In either case an oversized
// response must fail even when the caller only wants the raw bytes.
func readReply(body io.Reader, size, limit int64) ([]byte, error) {
	if size >= 0 && size <= limit {
		raw := make([]byte, size)
		if _, err := io.ReadFull(body, raw); err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		return raw, nil
	}
	if size < 0 {
		raw, err := io.ReadAll(io.LimitReader(body, limit+1))
		if err != nil {
			return nil, err
		}
		if int64(len(raw)) <= limit {
			return raw, nil
		}
	}
	return nil, &Error{Code: node.ErrorTooLarge, Msg: fmt.Sprintf("local API response exceeds %d bytes", limit)}
}
