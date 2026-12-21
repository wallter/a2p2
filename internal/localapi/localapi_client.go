package localapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

type Client struct {
	hc  *http.Client
	key func() string
}

const KeyHeader = "A2P2-Local-Key"

func (c *Client) WithKey(key func() string) *Client {
	c.key = key
	return c
}

func (c *Client) withKey(hr *http.Request) {
	if c.key != nil {
		if k := c.key(); k != "" {
			hr.Header.Set(KeyHeader, k)
		}
	}
}

const (
	clientDialTimeout = 5 * time.Second
	clientIdleTimeout = 30 * time.Second
)

func NewClient(sock string) *Client {
	return &Client{hc: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: clientDialTimeout}).DialContext(ctx, "unix", sock)
		},
		IdleConnTimeout: clientIdleTimeout,
	}}}
}

func NewClientWithTransport(rt http.RoundTripper) *Client {
	return &Client{hc: &http.Client{Transport: rt}}
}

func (c *Client) Close() {
	if c != nil && c.hc != nil {
		c.hc.CloseIdleConnections()
	}
}

type Error struct {
	Msg       string
	User      bool
	Code      string
	Retryable bool

	Unknown bool

	Cause error
}

func (e *Error) Error() string { return e.Msg }

func (e *Error) Unwrap() error { return e.Cause }

type Refusal struct {
	Error     string `json:"error"`
	Code      string `json:"code"`
	Retryable bool   `json:"retryable"`
}

func RefusalOf(err error) Refusal {
	var e *Error
	if errors.As(err, &e) {
		return Refusal{e.Msg, e.Code, e.Retryable}
	}
	return Refusal{"the a2p2 daemon is unavailable: " + err.Error(), node.ErrorUnavailable, true}
}

func (c *Client) BriefStatus(ctx context.Context) (BriefStatus, error) {
	var st BriefStatus
	err := c.Call(ctx, "status", StatusReq{Brief: true}, &st)
	return st, err
}

func (c *Client) Call(ctx context.Context, name string, req, resp any) error {
	_, err := c.CallRaw(ctx, name, req, resp)
	return err
}

func (c *Client) CallRaw(ctx context.Context, name string, req, resp any) ([]byte, error) {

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
		if res.StatusCode == http.StatusNotFound && ae.Error == UnknownCall {
			return nil, restartError("the call " + name)
		}
		if ae.Code == node.ErrorVersion || res.StatusCode == http.StatusNotFound && ae.Code == "" {

			return nil, c.versionError(ctx)
		}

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
