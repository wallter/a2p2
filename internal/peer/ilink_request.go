package peer

// Serving one request: the bounded reader, ServeHTTP's steps, and
// the unsigned refusals of the early steps.

import (
	"bufio"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

// ilinkMinHead is the shortest head of a signed request:
// `{"auth":{},"sig":"<6,300>","body":`. Before it the server may take that
// many bytes at once without taking one of BODY.
const ilinkMinHead = len(`{"auth":`) + len(`{}`) + len(`,"sig":"`) + core.ILinkSigChars + len(`","body":`)

// ilinkReader is a request body as the envelope's scanner reads it. While
// head is set it hands out bytes so that none past the envelope's head
// is taken from the connection: up to ilinkMinHead at once, then one at a
// time; after verification it reads freely.
type ilinkReader struct {
	r     io.Reader
	given int64
	head  bool
}

func (b *ilinkReader) Read(p []byte) (int, error) {
	if b.head && len(p) > 0 {
		lim := int64(1)
		if b.given < int64(ilinkMinHead) {
			lim = int64(ilinkMinHead) - b.given
		}
		if int64(len(p)) > lim {
			p = p[:lim]
		}
	}
	n, err := b.r.Read(p)
	b.given += int64(n)
	return n, err
}

func (s *ILinkServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// Deadlines first, so that nothing below, a refusal included, waits on
	// the requester longer than the head's time.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(ilinkHeadTimeout))
	_ = rc.SetWriteDeadline(time.Now().Add(ilinkWriteTimeout))
	// Step 0: header admission, held until the envelope's head is read.
	select {
	case s.head <- struct{}{}:
	default:
		s.unsigned(w, http.StatusServiceUnavailable, node.CodeUnavailable, "busy")
		return
	}
	var once sync.Once
	admitted := func() { once.Do(func() { <-s.head }) }
	defer admitted()

	// Step 1: the route, the method, the coding and a declared length.
	route := ilinkRoute(r.URL)
	if route == "" {
		s.refuseEarly(w, http.StatusNotFound, ilinkNotFound, "")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		s.refuseEarly(w, http.StatusMethodNotAllowed, node.CodeBadRequest, "method")
		return
	}
	for _, ce := range r.Header.Values("Content-Encoding") {
		if !strings.EqualFold(strings.TrimSpace(ce), "identity") {
			s.refuseEarly(w, http.StatusBadRequest, node.CodeBadRequest, "content coding")
			return
		}
	}
	entity := core.ILinkEntityMax(route, false)
	if r.ContentLength > entity {
		s.refuseEarly(w, http.StatusRequestEntityTooLarge, node.CodeTooLarge, "")
		return
	}
	body := &ilinkReader{r: r.Body, head: route != core.ILinkHello}
	br := bufio.NewReaderSize(body, 16<<10)

	// Step 2: the envelope's head, AUTH strict and its fields as 11.4.
	hd, err := core.ReadILinkHead(br)
	if err != nil {
		s.refuseEarly(w, http.StatusBadRequest, node.CodeBadRequest, "envelope")
		return
	}
	a, err := core.ParseILinkRequestAuth(hd.Auth)
	if err != nil || a.Route != route || (hd.Sig == nil) != (route == core.ILinkHello) {
		s.refuseEarly(w, http.StatusBadRequest, node.CodeBadRequest, "auth")
		return
	}
	if route == core.ILinkHello {
		s.serveHello(w, br, hd, a, admitted)
		return
	}
	headLen := body.given - int64(br.Buffered())
	admitted()

	// Step 3: this machine, this run, a fresh time.
	if a.Aud != s.node {
		s.refuseEarly(w, http.StatusUnauthorized, ilinkWrongAudience, "")
		return
	}
	if a.Run != s.run {
		s.refuseEarly(w, http.StatusUnauthorized, ilinkStaleRun, "")
		return
	}
	t, _ := core.ParseILinkTime(a.Time)
	if !s.nonces.freshNow(t) {
		s.refuseEarly(w, http.StatusUnauthorized, ilinkClockSkew, "")
		return
	}
	// Step 4: the key, from a log held here or from `key`, parsed once
	// here and checked to hash to node. Only a current member is in the
	// member class; a key from `key`, or a former member's, is a
	// stranger's.
	key := s.h.KeyOf(a.Node)
	fromKey := key == nil
	if fromKey && a.Key != "" {
		if key, err = core.ILinkRequestKey(a); err != nil {
			s.refuseEarly(w, http.StatusBadRequest, node.CodeBadRequest, "key")
			return
		}
	}
	if key == nil {
		s.refuseEarly(w, http.StatusUnauthorized, ilinkUnknownKey, "")
		return
	}
	// A key taken from AUTH is a stranger's even if the node became a
	// member since KeyOf was asked.
	member := !fromKey && s.h.IsCurrentMember(a.Node)
	// Step 5: a lookup only; the claim is step 8.
	if s.nonces.seen(a.Node, a.Nonce) {
		s.refuseEarly(w, http.StatusUnauthorized, ilinkReplay, "")
		return
	}
	// Step 6: the pre-auth budgets. A request a later budget refuses
	// gets back the tokens it took: only a verification spends them.
	var class *ilinkBucket // the bucket charged, refunded if refused later
	if member {
		if class = s.members.take(a.Node); class == nil {
			s.unsigned(w, http.StatusTooManyRequests, node.CodeRateLimited, "")
			return
		}
	} else {
		if s.fail.empty() || !s.strange.take() {
			s.unsigned(w, http.StatusServiceUnavailable, node.CodeUnavailable, "")
			return
		}
		class = s.strange
	}
	if !s.verify.take() {
		class.give()
		s.unsigned(w, http.StatusServiceUnavailable, node.CodeUnavailable, "")
		return
	}
	if !s.gate.enter(r.Context()) {
		class.give()
		s.verify.give()
		s.unsigned(w, http.StatusServiceUnavailable, node.CodeUnavailable, "")
		return
	}
	// Only strangers' failures shut strangers out: forged claims of a
	// member are bounded by that member's budget and must not lock joiners
	// out. A stranger reserves its failure before verifying, so strangers
	// verifying at once cannot fail past the budget; success returns it.
	if !member && !s.fail.take() {
		s.gate.leave()
		class.give()
		s.verify.give()
		s.unsigned(w, http.StatusServiceUnavailable, node.CodeUnavailable, "")
		return
	}
	// Step 7: both halves of the signature over AUTH's octets.
	ok := core.VerifyILinkRequest(key, hd.Auth, hd.Sig)
	if ok && !member {
		s.fail.give() // before leaving, so a stranger let in next finds it
	}
	s.gate.leave()
	s.verifies.Add(1)
	if !ok {
		s.unsigned(w, http.StatusUnauthorized, ilinkBadSignature, "")
		return
	}
	if s.verified != nil {
		s.verified()
	}
	ans := &ilinkAnswer{s: s, w: w, route: route, req: hd.Auth, aud: a.Node}

	// Step 8: the claim, under the one lock over both caches. Never
	// released, whatever happens next.
	switch s.nonces.claim(a.Node, a.Nonce, t, member) {
	case claimReplay:
		ans.fail(http.StatusUnauthorized, ilinkReplay, "", 0)
		return
	case claimFull:
		ans.fail(http.StatusServiceUnavailable, node.CodeUnavailable, "nonces", ilinkBusyWait)
		return
	}

	// Step 9: a body slot and the bytes reserved, then BODY (and CHUNK)
	// within the limits and 30 s, hashed as read.
	reserve := entity
	if r.ContentLength >= 0 {
		reserve = r.ContentLength
	}
	reserve = max(0, reserve-headLen)
	if !s.slots.take(a.Node, reserve, member) {
		ans.fail(http.StatusServiceUnavailable, node.CodeUnavailable, "busy", ilinkBusyWait)
		return
	}
	body.head = false
	_ = rc.SetReadDeadline(time.Now().Add(ilinkBodyTimeout))
	msg, code, detail := s.readBody(br, route, a)
	s.slots.give(a.Node, reserve, member)
	ans.bodyRead = code == ""
	// The answer's time starts now, not with the head: a body read late
	// in its 30 s still gets its signed answer. Once the body is read the
	// read deadline is cleared: a waiting pull is held longer than the
	// body's 30 s, and a passed deadline would end it.
	_ = rc.SetWriteDeadline(time.Now().Add(ilinkWriteTimeout))
	if code == "" {
		_ = rc.SetReadDeadline(time.Time{})
	}
	body, br = nil, nil // the head's buffers are not kept through a held pull
	if code != "" {
		st := http.StatusBadRequest
		if code == node.CodeTooLarge {
			st = http.StatusRequestEntityTooLarge
		}
		ans.fail(st, code, detail, 0)
		return
	}

	// Step 10: the route, as on the pinned listener, for the verified node.
	switch route {
	case core.ILinkPull:
		s.servePull(r, ans, a.Node, member, msg.body)
	case core.ILinkJoin:
		s.serveJoin(r.Context(), ans, key, msg.body)
	case core.ILinkFile:
		s.serveFile(r.Context(), ans, a.Node, member, msg)
	}
}

// ilinkMessage is a verified request's BODY and, on a file request, its
// parameters and CHUNK.
type ilinkMessage struct {
	body   []byte
	params core.ILinkFileParams
	chunk  []byte
}

// readBody is step 9's reading: the route's BODY, its hash against `h`,
// and on `file` the parameters paired with AUTH and CHUNK against `ch`
// and `cl`. A refusal is a code and a detail.
func (s *ILinkServer) readBody(br *bufio.Reader, route string, a core.ILinkRequestAuth) (ilinkMessage, string, string) {
	var m ilinkMessage
	readErr := func(err error) (ilinkMessage, string, string) {
		if errors.Is(err, core.ErrILinkTooLarge) {
			return m, node.CodeTooLarge, ""
		}
		return m, node.CodeBadRequest, "body"
	}
	if route != core.ILinkFile {
		b, sum, err := core.ReadILinkJSONBody(br, core.ILinkBodyMax(route, false))
		if err != nil {
			return readErr(err)
		}
		if sum != a.BodyHash {
			return m, ilinkBadHash, ""
		}
		m.body = b
		return m, "", ""
	}
	params, sum, err := core.ReadILinkFileParams(br)
	if err != nil {
		return readErr(err)
	}
	if sum != a.BodyHash {
		return m, ilinkBadHash, ""
	}
	p, err := core.ParseILinkFileParams(params)
	if err != nil || core.CheckILinkFileRequest(a, p) != nil {
		return m, node.CodeBadRequest, "params"
	}
	chunk, csum, err := core.ReadILinkChunk(br, a.ChunkLen)
	if err != nil {
		return readErr(err)
	}
	if int64(len(chunk)) != a.ChunkLen {
		return m, node.CodeBadRequest, "chunk length"
	}
	if len(chunk) > 0 && csum != a.ChunkHash {
		return m, ilinkBadHash, ""
	}
	m.body, m.params, m.chunk = params, p, chunk
	return m, "", ""
}

// refuseEarly is a refusal at steps 1 to 5, charged to the early-failure
// budget; while that is empty the connection is closed with no answer.
func (s *ILinkServer) refuseEarly(w http.ResponseWriter, st int, code, detail string) {
	if !s.early.take() {
		slog.Debug("link: refused without an answer", "code", code)
		if c, _, err := http.NewResponseController(w).Hijack(); err == nil {
			c.Close()
			return
		}
		panic(http.ErrAbortHandler)
	}
	s.unsigned(w, st, code, detail)
}

// unsigned writes an unsigned refusal: `{"error":"<code>"}`, with
// `detail` when there is one, no Retry-After. A requester treats it as a
// hint at most (PROTOCOL 11.7).
func (s *ILinkServer) unsigned(w http.ResponseWriter, st int, code, detail string) {
	slog.Debug("link: refused", "status", st, "code", code)
	closeUnread(w)
	b := node.PullErrorBody(&node.PullError{Code: code, Detail: detail})
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.WriteHeader(st)
	_, _ = w.Write(b)
}

// closeUnread makes an answer to a request whose body was not read the
// connection's last, with the read deadline already passed, so that the
// HTTP server neither waits for nor reads the rest of that body.
func closeUnread(w http.ResponseWriter) {
	w.Header().Set("Connection", "close")
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(-time.Second))
}
