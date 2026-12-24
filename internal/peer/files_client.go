package peer

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

type FileClient struct {
	pc *PullClient
}

var _ wire.FileTransport = (*FileClient)(nil)

func NewFileClient(pc *PullClient) *FileClient { return &FileClient{pc: pc} }

func (c *FileClient) CanDial(peer string) bool {
	for _, a := range c.pc.book.Addrs(peer) {
		if c.pc.usable(a) {
			if _, refused := c.pc.book.Rule(peer, a); refused == "" {
				return true
			}
		}
	}
	return false
}

func (c *FileClient) do(ctx context.Context, peer, method, path string, hdr http.Header, body func() io.Reader, n int64) (*http.Response, func(), error) {
	return c.doOn(ctx, peer, method, path, hdr, body, n, body == nil)
}

func (c *FileClient) doOn(ctx context.Context, peer, method, path string, hdr http.Header, body func() io.Reader, n int64, failover bool) (*http.Response, func(), error) {
	if c.pc.err != nil {
		return nil, nil, c.pc.err
	}
	if !core.ValidNode(peer) {
		return nil, nil, errors.New("peer: bad node id")
	}
	hc, release := c.pc.acquire(peer)
	lastErr := errors.New("peer: no usable address")
	for _, addr := range c.pc.book.Addrs(peer) {
		if !c.pc.dialled(peer, addr) {
			continue
		}
		u := url.URL{Scheme: "https", Host: addr, Path: path}
		var b io.Reader
		if body != nil {
			b = body()
		}
		hr, err := http.NewRequestWithContext(ctx, method, u.String(), b)
		if err != nil {
			continue
		}
		hr.Header = hdr.Clone()
		if b != nil {
			hr.ContentLength = n
		}
		resp, err := hc.Do(hr)
		if err != nil {
			lastErr = err
			if ctx.Err() != nil || !failover {
				break
			}
			continue
		}
		c.pc.book.Worked(peer, addr)
		return resp, release, nil
	}
	release()
	return nil, nil, lastErr
}

func filePathOf(room, msg, sha string) string { return pathFileV3 + room + "/" + msg + "/" + sha }

func (c *FileClient) GetFile(ctx context.Context, peer string, q wire.FileGet) (*wire.FileReply, error) {
	ctx, cancel := context.WithTimeout(ctx, fileDeadline)
	hdr := http.Header{}
	if q.Offset > 0 {
		hdr.Set("Range", "bytes="+core.FormatOffset(q.Offset)+"-")
	}
	resp, release, err := c.do(ctx, peer, http.MethodGet, filePathOf(q.Room, q.Msg, q.SHA384), hdr, nil, 0)
	if err != nil {
		cancel()
		return nil, err
	}
	rep := &wire.FileReply{Status: resp.StatusCode}
	switch resp.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
		rep.Offset, rep.Length, rep.Total = 0, resp.ContentLength, resp.ContentLength
		if resp.StatusCode == http.StatusPartialContent {
			n, m, total, ok := contentRange(resp.Header.Get("Content-Range"))
			if !ok || m-n+1 != resp.ContentLength {
				resp.Body.Close()
				release()
				cancel()
				return &wire.FileReply{Status: 0}, errors.New("peer: bad Content-Range")
			}
			rep.Offset, rep.Total = n, total
		}
		rep.Body = &cancelBody{resp.Body, func() { cancel(); release() }}
		return rep, nil
	case http.StatusAccepted:
		var b struct {
			State string `json:"state"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 256)).Decode(&b)
		rep.State = b.State
		rep.RetryAfter = retryAfter(resp)
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		rep.RetryAfter = retryAfter(resp)
	}
	resp.Body.Close()
	release()
	cancel()
	return rep, nil
}

type cancelBody struct {
	io.ReadCloser
	cancel func()
}

func (b *cancelBody) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

func retryAfter(resp *http.Response) time.Duration {
	s, err := strconv.Atoi(resp.Header.Get("Retry-After"))
	if err != nil || s <= 0 {
		return 0
	}
	if maxSec := int(core.HolderDelayMax / time.Second); s > maxSec {
		return core.HolderDelayMax
	}
	return time.Duration(s) * time.Second
}

func (c *FileClient) PutFile(ctx context.Context, peer string, q wire.FilePut, body io.Reader) (int, int64, error) {
	ctx, cancel := context.WithTimeout(ctx, fileDeadline)
	defer cancel()
	hdr := http.Header{}
	hdr.Set("Content-Type", "application/octet-stream")
	hdr.Set("Content-Range", "bytes "+core.FormatOffset(q.Offset)+"-"+core.FormatOffset(q.Offset+q.Length-1)+"/"+core.FormatOffset(q.Total))
	resp, release, err := c.do(ctx, peer, http.MethodPut, filePathOf(q.Room, q.Msg, q.SHA384), hdr, func() io.Reader { return body }, q.Length)
	if err != nil {
		return 0, 0, err
	}
	defer func() {
		resp.Body.Close()
		release()
	}()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, 0, nil
	}
	var b struct {
		Have int64 `json:"have"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256)).Decode(&b); err != nil {
		return 0, 0, err
	}
	return http.StatusOK, b.Have, nil
}
