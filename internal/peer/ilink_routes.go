package peer

// The link's routes on the client: Pull, GetFile and PutFile, and Join.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

// ---- pulls ----

// Pull sends req to peer at link URL u (node.PullTransport for one URL).
// A waiting pull's wait_ms is held to this URL's hold estimate. Every
// request after the first is charged with node.PullAttempt. A signed
// refusal is a *node.PullError (a signed 413 halves the offer, PROTOCOL
// 4.5); anything else that fails is a transport failure.
func (c *ILinkClient) Pull(ctx context.Context, peer, u string, req *node.PullRequest) (*node.PullResponse, error) {
	if !core.ValidNode(peer) {
		return nil, errors.New("peer: bad node id")
	}
	q := *req
	var hold time.Duration
	if q.WaitMS > 0 {
		hold = c.hold(u).current(c.now())
		q.WaitMS = min(q.WaitMS, hold.Milliseconds())
	}
	payload, err := json.Marshal(&q)
	if err != nil {
		return nil, err
	}
	if int64(len(payload)) > core.ILinkBodyMax(core.ILinkPull, false) || int64(len(payload)) > maxPullBody {
		return nil, &node.PullError{Status: http.StatusRequestEntityTooLarge, Code: node.CodeTooLarge, Detail: "not sent"}
	}
	cctx, cancel := context.WithTimeout(ctx, time.Duration(q.WaitMS)*time.Millisecond+ilinkTimeout)
	defer cancel()
	var start time.Time // of the last attempt, not of a hello before it
	cctx = context.WithValue(cctx, attemptStartKey{}, &start)
	ans, err := c.call(cctx, peer, u, core.ILinkPull, payload, nil, false, node.PullAttempt)
	if q.WaitMS > 0 && q.WaitMS == hold.Milliseconds() && ctx.Err() == nil && !start.IsZero() {
		// Only a pull that asked for the whole hold says anything of it.
		c.hold(u).observe(c.now(), c.now().Sub(start), err == nil, hold)
	}
	if err != nil {
		return nil, err
	}
	defer ans.done()
	st := ans.auth.Status
	switch {
	case st == http.StatusOK:
		r, err := node.DecodePullResponse(ans.body)
		if err != nil {
			return nil, &ILinkError{URL: u, Reason: "signed answer is not a pull response"}
		}
		return r, nil
	case st == http.StatusUnauthorized, st == http.StatusBadRequest && errorCode(ans.body) == "bad_hash":
		// Step 8's signed replay, step 9's hash: no fault of the peer's
		// data, a transport failure (PROTOCOL 11.11).
		return nil, &ILinkError{URL: u, Reason: fmt.Sprintf("signed %d %s", st, errorCode(ans.body))}
	}
	return nil, node.DecodePullError(st, ans.body, time.Duration(ans.auth.RetryAfter)*time.Second)
}

// errorCode is the "error" of a signed error BODY, or "".
func errorCode(b []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(b, &e) != nil || len(e.Error) > 64 {
		return ""
	}
	return e.Error
}

// ---- files ----

// fileDeadlineLink bounds one file request of at most 1 MiB.
var fileDeadlineLink = 60 * time.Second

// GetFile asks peer at u for at most 1 MiB of q from q.Offset: one link
// request (node.Files asks again from the next offset). The range and
// total come from signed fields only; the chunk was checked against ch
// and cl before the reply is made.
func (c *ILinkClient) GetFile(ctx context.Context, peer, u string, q node.FileGet) (*node.FileReply, error) {
	if !core.ValidNode(peer) {
		return nil, errors.New("peer: bad node id")
	}
	p := core.ILinkFileParams{Op: core.ILinkGet, Room: q.Room, Msg: q.Msg, SHA384: q.SHA384, Offset: q.Offset}
	params, err := p.Encode()
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, fileDeadlineLink)
	defer cancel()
	ans, err := c.call(cctx, peer, u, core.ILinkFile, params, nil, false, nil)
	if err != nil {
		return nil, err
	}
	st := ans.auth.Status
	fa, err := core.ParseILinkFileAnswer(core.ILinkGet, st, ans.body)
	if err == nil {
		err = core.CheckILinkFileAnswer(core.ILinkGet, ans.auth, fa)
	}
	if err != nil {
		ans.done()
		return nil, &ILinkError{URL: u, Reason: "file answer: " + err.Error()}
	}
	rep := &node.FileReply{Status: st}
	switch st {
	case http.StatusOK, http.StatusPartialContent:
		if fa.Offset != q.Offset {
			ans.done()
			return nil, &ILinkError{URL: u, Reason: "file answer at another offset"}
		}
		rep.Total, rep.Offset, rep.Length = fa.Total, fa.Offset, ans.auth.ChunkLen
		rep.Body = &releaseBody{Reader: bytes.NewReader(ans.chunk), release: ans.done}
		return rep, nil
	case http.StatusAccepted:
		rep.State = fa.State
		rep.RetryAfter = time.Duration(ans.auth.RetryAfter) * time.Second
	case http.StatusUnauthorized:
		ans.done()
		return nil, &ILinkError{URL: u, Reason: "signed 401 " + fa.Error}
	case http.StatusBadRequest:
		if fa.Error == "bad_hash" {
			ans.done()
			return nil, &ILinkError{URL: u, Reason: "signed 400 bad_hash"}
		}
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		rep.RetryAfter = time.Duration(ans.auth.RetryAfter) * time.Second
	}
	// A 404 is never an old version on the link (PROTOCOL 11.8): Old stays false.
	ans.done()
	return rep, nil
}

// releaseBody gives the buffered bytes back when closed.
type releaseBody struct {
	*bytes.Reader
	release func()
}

func (b *releaseBody) Close() error { b.release(); return nil }

// PutFile uploads q.Length bytes of body at q.Offset to peer at u, in
// link requests of at most 1 MiB. It returns the status and what the
// receiver then holds: the last signed have. A request that gets no
// signed answer ends the call with an error and never guesses have: the
// uploader's next attempt starts at offset 0, which the receiver accepts
// and which restarts its part (PROTOCOL 11.8).
func (c *ILinkClient) PutFile(ctx context.Context, peer, u string, q node.FilePut, body io.Reader) (int, int64, error) {
	if !core.ValidNode(peer) {
		return 0, 0, errors.New("peer: bad node id")
	}
	if q.Length < 1 || q.Offset < 0 || q.Offset+q.Length > q.Total {
		return 0, 0, errors.New("peer: bad upload range")
	}
	off, end := q.Offset, q.Offset+q.Length
	have := int64(0)
	buf := make([]byte, min(int64(core.ILinkChunkMax), q.Length))
	for off < end {
		n := min(int64(core.ILinkChunkMax), end-off)
		chunk := buf[:n]
		if _, err := io.ReadFull(body, chunk); err != nil {
			return 0, 0, err
		}
		p := core.ILinkFileParams{Op: core.ILinkPut, Room: q.Room, Msg: q.Msg, SHA384: q.SHA384, Offset: off, Total: q.Total}
		params, err := p.Encode()
		if err != nil {
			return 0, 0, err
		}
		cctx, cancel := context.WithTimeout(ctx, fileDeadlineLink)
		ans, err := c.call(cctx, peer, u, core.ILinkFile, params, chunk, false, nil)
		cancel()
		if err != nil {
			return 0, 0, err // no signed answer: no have is guessed
		}
		st := ans.auth.Status
		fa, err := core.ParseILinkFileAnswer(core.ILinkPut, st, ans.body)
		if err == nil {
			err = core.CheckILinkFileAnswer(core.ILinkPut, ans.auth, fa)
		}
		ans.done()
		switch {
		case err != nil:
			return 0, 0, &ILinkError{URL: u, Reason: "file answer: " + err.Error()}
		case st == http.StatusUnauthorized || st == http.StatusBadRequest && fa.Error == "bad_hash":
			return 0, 0, &ILinkError{URL: u, Reason: fmt.Sprintf("signed %d %s", st, fa.Error)}
		case st != http.StatusOK:
			// A refusal stops the upload, after stored chunks too.
			return st, 0, nil
		case fa.Have != off+n || fa.Have > q.Total:
			return 0, 0, &ILinkError{URL: u, Reason: "file answer: have is not offset + cl"}
		}
		have, off = fa.Have, fa.Have
	}
	return http.StatusOK, have, nil
}

// ---- joins ----

// Join sends one join request to the admin machine server at link URL u
// (PROTOCOL 11.9): a hello first, whose key must hash to server; then
// check(server) before any byte of body is sent; then the request,
// signed and carrying this machine's key, which is the joiner's identity
// at the server.
func (c *ILinkClient) Join(ctx context.Context, u, server string, check func(string) error, body []byte) (node.JoinReply, error) {
	if !core.ValidNode(server) {
		return node.JoinReply{}, errors.New("peer: a link join needs the admin machine's node id")
	}
	cctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	s := c.state(server, u)
	if err := c.hello(cctx, server, u, s, c.snap(s).gen, false); err != nil {
		return node.JoinReply{}, err
	}
	if err := check(server); err != nil {
		return node.JoinReply{}, err
	}
	ans, err := c.call(cctx, server, u, core.ILinkJoin, body, nil, true, nil)
	if err != nil {
		return node.JoinReply{}, err
	}
	defer ans.done()
	if ans.auth.Status == http.StatusUnauthorized {
		return node.JoinReply{}, &ILinkError{URL: u, Reason: "signed 401 " + errorCode(ans.body)}
	}
	return node.JoinReply{Status: ans.auth.Status, Body: bytes.Clone(ans.body),
		RetryAfter: time.Duration(ans.auth.RetryAfter) * time.Second}, nil
}
