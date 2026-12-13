package peer

// The signed answer to one verified request: ilinkAnswer and its
// fail, pullError, fileError and send.

import (
	"bytes"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

// ilinkAnswer writes the signed answers to one verified request (or a
// hello).
type ilinkAnswer struct {
	s     *ILinkServer
	w     http.ResponseWriter
	route string
	req   []byte // the request's AUTH octets
	aud   string // the verified requester; "" for hello
	// bodyRead: the whole request was read (else the answer closes the
	// connection, closeUnread). hello answers set it.
	bodyRead bool
	// done, for a fetched chunk, is its lease's end: the write is cut
	// when it ends.
	done <-chan struct{}
}

// fail is a signed refusal with `{"error":code[,"detail"]}`.
func (an *ilinkAnswer) fail(st int, code, detail string, ra time.Duration) {
	an.send(st, node.PullErrorBody(&node.PullError{Code: code, Detail: detail}), nil, ra)
}

// pullError is a signed refusal of the pull route, its body as on the
// pinned route.
func (an *ilinkAnswer) pullError(e *node.PullError) {
	an.send(e.Status, node.PullErrorBody(e), nil, e.RetryAfter)
}

// fileError is a signed refusal of the file route: every not_held the
// same 404 with no detail; nil or an error that is not the node's a 503.
func (an *ilinkAnswer) fileError(err error) {
	var pe *node.PullError
	if !errors.As(err, &pe) || pe.Status < 400 || pe.Status > 599 {
		pe = &node.PullError{Status: http.StatusServiceUnavailable, Code: node.CodeUnavailable, RetryAfter: time.Second}
	}
	if pe.Code == node.CodeNotHeld {
		an.send(http.StatusNotFound, []byte(`{"error":"not_held"}`), nil, 0)
		return
	}
	detail := pe.Detail
	if len(detail) > core.ILinkDetailMax {
		detail = ""
	}
	an.fail(pe.Status, pe.Code, detail, pe.RetryAfter)
}

// send writes a signed answer with status st, BODY body and, on a
// fetched chunk, CHUNK; `ra` from wait on a 429, a 503 or a file 202.
func (an *ilinkAnswer) send(st int, body, chunk []byte, wait time.Duration) {
	s := an.s
	ra := 0
	if st == http.StatusTooManyRequests || st == http.StatusServiceUnavailable ||
		(an.route == core.ILinkFile && st == http.StatusAccepted) {
		ra = min(core.ILinkRetryAfterMax, max(1, int(math.Ceil(wait.Seconds()))))
	}
	auth := core.ILinkResponseAuth{Route: an.route, Node: s.node, Aud: an.aud, ReqHash: core.ILinkHash(an.req),
		Status: st, Time: core.ILinkTime(s.nonces.now()), Run: s.run, BodyHash: core.ILinkHash(body), RetryAfter: ra}
	if an.route == core.ILinkHello {
		auth.Key = s.pub
	}
	if len(chunk) > 0 {
		auth.ChunkHash, auth.ChunkLen = core.ILinkHash(chunk), int64(len(chunk))
	}
	enc, err := auth.Encode()
	var sig []byte
	if err == nil {
		sig, err = core.SignILinkResponse(s.id.Key, enc)
	}
	var buf bytes.Buffer
	if err == nil {
		buf.Grow(core.ILinkHeadMax + len(body) + 1 + len(chunk))
		err = core.WriteILinkEnvelope(&buf, enc, sig, body, chunk)
	}
	if err != nil {
		// Only a status or body the matrix refuses gets here: a bug.
		slog.Error("link: answer not signed", "route", an.route, "status", st, "err", err)
		s.unsigned(an.w, http.StatusInternalServerError, node.CodeUnavailable, "")
		return
	}
	ct := "application/json"
	if len(chunk) > 0 {
		ct = "application/octet-stream"
	}
	if !an.bodyRead {
		closeUnread(an.w)
	}
	if revoked(an.done) {
		an.done = nil
		an.fileError(node.ErrNotHeldFile)
		return
	}
	if an.done != nil {
		rc := http.NewResponseController(an.w)
		ended := make(chan struct{})
		cut := make(chan struct{})
		go func() {
			defer close(cut)
			select {
			case <-an.done:
				_ = rc.SetWriteDeadline(time.Now())
			case <-ended:
			}
		}()
		defer func() { close(ended); <-cut }()
	}
	an.w.Header().Set("Content-Type", ct)
	an.w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	an.w.WriteHeader(st)
	_, _ = an.w.Write(buf.Bytes())
}
