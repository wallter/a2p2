package peer

// The link's routes on the server: serveHello, servePull,
// serveJoin and serveFile.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

// serveHello answers a hello: unsigned, unverified, no nonce kept; the
// answer is signed and bound to it by `rh`, within the hello budget.
func (s *ILinkServer) serveHello(w http.ResponseWriter, br *bufio.Reader, hd core.ILinkHead, a core.ILinkRequestAuth, admitted func()) {
	b, _, err := core.ReadILinkJSONBody(br, int64(len(core.ILinkHelloRequestBody)))
	if err != nil || string(b) != core.ILinkHelloRequestBody {
		s.refuseEarly(w, http.StatusBadRequest, node.CodeBadRequest, "body")
		return
	}
	admitted()
	if a.Aud != s.node {
		s.refuseEarly(w, http.StatusUnauthorized, ilinkWrongAudience, "")
		return
	}
	if !s.hello.take() {
		s.unsigned(w, http.StatusServiceUnavailable, node.CodeUnavailable, "")
		return
	}
	ans := &ilinkAnswer{s: s, w: w, route: core.ILinkHello, req: hd.Auth, bodyRead: true}
	ans.send(http.StatusOK, core.EncodeILinkHelloAnswer(s.nonces.now()), nil, 0)
}

// servePull is the pull route (PROTOCOL 4) for the verified node from,
// with the pinned route's per-peer rate and concurrency.
func (s *ILinkServer) servePull(r *http.Request, ans *ilinkAnswer, from string, member bool, body []byte) {
	q, perr := node.DecodePullRequest(body)
	if perr != nil {
		ans.pullError(perr)
		return
	}
	lim := s.pulls.lim
	if !member {
		lim = s.pulls.strangers
	}
	if ok, wait := lim.take(from); !ok {
		ans.pullError(&node.PullError{Status: http.StatusTooManyRequests, Code: node.CodeRateLimited, RetryAfter: wait})
		return
	}
	if !s.pulls.enter(from) {
		ans.pullError(&node.PullError{Status: http.StatusTooManyRequests, Code: node.CodeRateLimited,
			Detail: "concurrent", RetryAfter: time.Second})
		return
	}
	var once sync.Once
	leave := func() { once.Do(func() { s.pulls.leave(from) }) }
	defer leave()
	_ = http.NewResponseController(ans.w).SetWriteDeadline(time.Now().Add(time.Duration(q.WaitMS)*time.Millisecond + pullSlack))
	ctx, cancel := context.WithCancel(node.WithHoldNotice(r.Context(), leave))
	defer cancel()
	defer context.AfterFunc(s.closing, cancel)()
	resp, err := s.h.Serve(node.WithSource(ctx, r.RemoteAddr), from, q)
	if err != nil {
		var pe *node.PullError
		switch {
		case errors.As(err, &pe):
			if pe.Code == node.CodeNotMember {
				s.pulls.noteRefused(from)
			}
		case s.closing.Err() != nil:
			pe = &node.PullError{Status: http.StatusServiceUnavailable, Code: node.CodeUnavailable, Detail: "closing"}
		case r.Context().Err() != nil:
			return // the requester went away
		default:
			pe = &node.PullError{Status: http.StatusServiceUnavailable, Code: node.CodeUnavailable}
		}
		ans.pullError(pe)
		return
	}
	b, err := json.Marshal(resp)
	if err != nil || int64(len(b)) > min(maxPullResp, core.ILinkBodyMax(core.ILinkPull, true)) {
		ans.pullError(&node.PullError{Status: http.StatusServiceUnavailable, Code: node.CodeUnavailable})
		return
	}
	ans.send(http.StatusOK, b, nil, 0)
}

// serveJoin is the join route (PROTOCOL 5) for the key whose signature
// verified. Every link join is from one source, "link", for the join
// route's per-source budgets; the join server's per-key limit applies as
// on the pinned route.
func (s *ILinkServer) serveJoin(ctx context.Context, ans *ilinkAnswer, key *core.PublicKey, body []byte) {
	if ok, wait := s.joins.take(ilinkJoinSource, joinRead); !ok {
		ans.fail(http.StatusTooManyRequests, node.CodeRateLimited, "", wait)
		return
	}
	if ok, wait := s.joins.allow(ilinkJoinSource, joinOp(body) == node.JoinPoll); !ok {
		ans.fail(http.StatusTooManyRequests, node.CodeRateLimited, "", wait)
		return
	}
	rp := s.h.Handle(ctx, key, ilinkJoinSource, body)
	if rp.Status < 200 || rp.Status > 599 {
		rp = node.JoinReply{Status: http.StatusServiceUnavailable, RetryAfter: time.Second}
	}
	b := rp.Body
	switch {
	case len(b) == 0 && rp.Status >= 400:
		code := node.CodeUnavailable
		if rp.Status == http.StatusTooManyRequests {
			code = node.CodeRateLimited
		}
		b = node.PullErrorBody(&node.PullError{Code: code})
	case len(b) == 0:
		b = []byte("{}") // BODY is always an object
	}
	ans.send(rp.Status, b, nil, rp.RetryAfter)
}

// ilinkJoinSource is the source every link join is counted under.
const ilinkJoinSource = "link"

// serveFile is the file route (PROTOCOL 10.3, 10.5, 11.8) for the
// verified node from, with the pinned route's per-peer limits: one
// request moves at most one chunk of 1 MiB.
func (s *ILinkServer) serveFile(ctx context.Context, ans *ilinkAnswer, from string, member bool, m ilinkMessage) {
	if s.files == nil {
		ans.fileError(node.ErrNotHeldFile)
		return
	}
	if !s.fileLim.of(!member).allow(from) {
		ans.fileError(&node.PullError{Status: http.StatusTooManyRequests, Code: node.CodeRateLimited, RetryAfter: time.Second})
		return
	}
	p := m.params
	if p.Op == core.ILinkPut {
		have, err := s.files.ServePut(ctx, from, node.FilePut{Room: p.Room, Msg: p.Msg, SHA384: p.SHA384,
			Offset: p.Offset, Length: int64(len(m.chunk)), Total: p.Total}, bytes.NewReader(m.chunk))
		if err != nil {
			ans.fileError(err)
			return
		}
		b, err := core.ILinkFileAnswer{Have: have}.Encode(core.ILinkPut, http.StatusOK)
		if err != nil {
			ans.fileError(nil)
			return
		}
		ans.send(http.StatusOK, b, nil, 0)
		return
	}
	fs, err := s.files.ServeGet(ctx, from, node.FileGet{Room: p.Room, Msg: p.Msg, SHA384: p.SHA384, Offset: p.Offset})
	if err != nil {
		ans.fileError(err)
		return
	}
	if fs.Status == http.StatusAccepted {
		b, err := core.ILinkFileAnswer{State: fs.State}.Encode(core.ILinkGet, http.StatusAccepted)
		if err != nil {
			ans.fileError(nil)
			return
		}
		ans.send(http.StatusAccepted, b, nil, fs.RetryAfter)
		return
	}
	// The body, and with it the lease on the decision and the transfer
	// slot, is held until the answer is written: a revocation before the
	// write refuses it, one during the write cuts it (as the pinned route).
	defer fs.Body.Close()
	chunk, err := io.ReadAll(io.LimitReader(fs.Body, min(fs.Length, core.ILinkChunkMax)))
	switch {
	case revoked(fs.Done):
		ans.fileError(node.ErrNotHeldFile)
		return
	case err != nil || len(chunk) == 0:
		ans.fileError(nil)
		return
	}
	st := http.StatusPartialContent
	if fs.Offset == 0 && int64(len(chunk)) == fs.Total {
		st = http.StatusOK
	}
	b, err := core.ILinkFileAnswer{Total: fs.Total, Offset: fs.Offset}.Encode(core.ILinkGet, st)
	if err != nil {
		ans.fileError(nil)
		return
	}
	ans.done = fs.Done
	ans.send(st, b, chunk, 0)
}

// revoked reports whether done, a FileServe's Done, has ended.
func revoked(done <-chan struct{}) bool {
	if done == nil {
		return false
	}
	select {
	case <-done:
		return true
	default:
		return false
	}
}
