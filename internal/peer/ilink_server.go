package peer

// The inspectable link's server (PROTOCOL 11): plain HTTP/1.1 behind
// whatever TLS an ingress or a reading proxy terminates, every request
// and response signed by a machine key over its exact AUTH octets. The
// requester is the node whose signature verified, never a field taken on
// its word. Steps 0 to 7 (PROTOCOL 11.5) read no byte of BODY, sign
// nothing and touch no database; every refusal there is unsigned. From
// step 8 every answer is signed. The routes are served through the node
// interfaces the pinned listener uses (PullHandler, JoinHandler,
// FileHandler), never through the pinned routes' HTTP handlers, so a
// request is authenticated in exactly one way.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

// ILinkRoutePath is the path of a link route below a URL's prefix:
// "<prefix>/l/v3/<route>".
const ILinkRoutePath = "/l/v3/"

// ILinkMembers is what the link server asks the node before it verifies
// a request (node.Rooms): the key a node signs with, from any room log
// held here (KeyOf, historical), and whether that node is a member of a
// room here now (IsCurrentMember), which alone puts a requester in the
// member class of the pre-auth limits.
type ILinkMembers interface {
	KeyOf(node string) *core.PublicKey
	IsCurrentMember(node string) bool
}

// ILinkHandler is what the link server needs from the node: the join and
// pull exchanges, the two lookups, and, if it has it, FileHandler.
type ILinkHandler interface {
	Handler
	ILinkMembers
}

// Error codes of the link's own refusals (PROTOCOL 11.11) besides the
// pull route's.
const (
	ilinkWrongAudience = "wrong_audience"
	ilinkStaleRun      = "stale_run"
	ilinkClockSkew     = "clock_skew"
	ilinkUnknownKey    = "unknown_key"
	ilinkReplay        = "replay"
	ilinkBadSignature  = "bad_signature"
	ilinkBadHash       = "bad_hash"
	ilinkNotFound      = "not_found"
)

// ILinkServer serves one link listener. Its run, 16 random bytes drawn
// when it is made, is named by every request: a request signed for
// another run, before a restart, is refused whatever its time.
type ILinkServer struct {
	id      *Identity
	node    string
	pub     string // this machine's key as a hello answer carries it
	run     string
	h       ILinkHandler
	files   FileHandler // nil: the file route answers not_held
	closing context.Context
	now     func() time.Time // the wall clock (tests change it)

	nonces  *nonceCache
	head    chan struct{} // header admission
	early   *ilinkBucket
	strange *ilinkBucket
	verify  *ilinkBucket
	fail    *ilinkBucket
	hello   *ilinkBucket
	members *memberBuckets
	gate    *verifyGate
	slots   *bodySlots
	conns   *connCap    // set by ServeILink
	pulls   *pullServer // the pull route's limits per verified node
	fileLim limiters
	joins   *sourceLimit

	// verified, if set, is called when a signature has verified (tests).
	verified func()
	// verifies counts signatures checked (tests).
	verifies atomic.Int64
}

// NewILinkServer makes a link server for id, answered by h, with a new
// run.
func NewILinkServer(id *Identity, h ILinkHandler) (*ILinkServer, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, err
	}
	return newILinkServer(id, h, hex.EncodeToString(b[:]), time.Now), nil
}

func newILinkServer(id *Identity, h ILinkHandler, run string, now func() time.Time) *ILinkServer {
	s := &ILinkServer{id: id, node: id.NodeID(), pub: core.ILinkKey(id.Key.Public()), run: run, h: h,
		closing: context.Background(), now: now}
	if fh, ok := h.(FileHandler); ok {
		s.files = fh
	}
	clock := func() time.Time { return s.now() }
	s.nonces = newNonceCache(clock)
	s.head = make(chan struct{}, ilinkHeadAdmission)
	s.early = newILinkBucket(clock, ilinkEarlyBurst, ilinkEarlyRate)
	s.strange = newILinkBucket(clock, ilinkStrangerBurst, ilinkStrangerRate)
	s.verify = newILinkBucket(clock, ilinkVerifyBurst, ilinkVerifyRate)
	s.fail = newILinkBucket(clock, ilinkFailBurst, ilinkFailRate)
	s.hello = newILinkBucket(clock, ilinkHelloBurst, ilinkHelloRate)
	s.members = newMemberBuckets(clock, h.IsCurrentMember)
	s.gate = newVerifyGate()
	s.slots = newBodySlots()
	s.pulls = newPullServer(context.Background(), h)
	s.fileLim = newLimiters()
	s.joins = newSourceLimit()
	return s
}

// Run is the server's run id, 32 lowercase hex.
func (s *ILinkServer) Run() string { return s.run }

// ServeILink serves s on ln until ctx ends, then shuts down as the pinned
// listener does: requests in progress, held pulls among them, are
// cancelled, and the server waits up to 5 s for them.
func ServeILink(ctx context.Context, ln net.Listener, s *ILinkServer) error {
	s.closing = ctx
	s.pulls.closing = ctx
	protos := new(http.Protocols)
	protos.SetHTTP1(true) // plain HTTP/1.1 only: no h2c
	srv := &http.Server{
		Handler:           s,
		Protocols:         protos,
		ReadHeaderTimeout: ilinkHeadTimeout,
		IdleTimeout:       ilinkIdleTimeout,
		// Go reads up to MaxHeaderBytes + 4,096 bytes of request line
		// and headers: together PROTOCOL 11.3's 8 KiB.
		MaxHeaderBytes: core.ILinkRequestHeaders - 4096,
		ErrorLog:       slog.NewLogLogger(slog.Default().Handler(), slog.LevelDebug),
		BaseContext:    func(net.Listener) context.Context { return ctx },
	}
	down, failed := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(down)
		select {
		case <-ctx.Done():
		case <-failed:
			return
		}
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if srv.Shutdown(sctx) != nil {
			srv.Close()
		}
	}()
	s.conns = newConnCap(ln)
	err := srv.Serve(s.conns)
	if !errors.Is(err, http.ErrServerClosed) {
		close(failed)
		srv.Close()
		return err
	}
	<-down
	return nil
}

// ilinkRoute is the route u names: a path ending in "/l/v3/<route>" at a
// segment boundary, below any prefix an ingress keeps or adds, with no
// query, no empty, "." or ".." segment and no encoded "/"; "" otherwise.
func ilinkRoute(u *url.URL) string {
	p := u.Path
	if u.RawQuery != "" || u.ForceQuery || !strings.HasPrefix(p, "/") ||
		strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") {
		return ""
	}
	for _, seg := range strings.Split(p[1:], "/") {
		if seg == "" || seg == "." || seg == ".." {
			return ""
		}
	}
	i := strings.LastIndex(p, ILinkRoutePath)
	if i < 0 {
		return ""
	}
	switch r := p[i+len(ILinkRoutePath):]; r {
	case core.ILinkHello, core.ILinkPull, core.ILinkJoin, core.ILinkFile:
		return r
	}
	return ""
}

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
