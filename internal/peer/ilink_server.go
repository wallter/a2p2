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
//
// This file holds the server and its listener; reading a request is in
// ilink_request.go, the routes in ilink_serve.go and the answers in
// ilink_answer.go.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/wallter/a2p2/internal/core"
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
