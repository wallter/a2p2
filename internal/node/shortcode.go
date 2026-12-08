package node

// Short invite codes, Mode P (the pinned introducer). An admin issues an
// invite with a 6-symbol code beside its long token; a joiner whose
// machine already pins the admin (the configured introducer, a member of
// a room held here, or the admin of a join recorded here) sends the code
// over pinned mutual TLS, POST /p/v3/short op resolve, and gets the long
// token back byte for byte. Resolving binds the invite to the resolver's
// key, as a first open does, so only that key can use the token. From
// there the join is the long token's: JoinPreview, JoinAccept, the
// admin's person approving. The joiner never dials a machine it does not
// pin to resolve a code.

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// Short code limits and timing.
const (
	ShortCodeTTL = 10 * time.Minute // a code resolves this long; its invite lives JoinInviteTTL
	// The global candidate budget of resolve: 30 candidates a minute with
	// a burst of 10, charged before any lookup, its level kept in the
	// store so that a restart does not refill it.
	ShortBudgetPerMinute = 30
	ShortBudgetBurst     = 10
	MaxShortRequestSize  = 256 // bytes of a resolve body
	// ShortOpResolve is the only operation of /p/v3/short.
	ShortOpResolve = "resolve"
	// CodeNoCode: no live code matches (unknown, used by another key,
	// cancelled or expired).
	CodeNoCode = "no_code"
	// ReasonShortCancelled is the reason a cancelled short invite is
	// revoked with.
	ReasonShortCancelled = "the short code was cancelled on this machine"
)

var shortBudget = store.ShortBudget{Interval: time.Minute / ShortBudgetPerMinute, Burst: ShortBudgetBurst}

// Errors of short codes that a person is shown.
var (
	ErrShortNoCode      = &UserError{"This code was already used or has expired; ask for a new one", ErrorShortNoCode}
	ErrShortUnsupported = &UserError{"That machine does not offer short codes; ask for a long invite", ErrorShortUnsupported}
)

// errShortUnpinned is the refusal of a code to be resolved at host, where
// this machine pins no machine.
func errShortUnpinned(host string) error {
	return codedErr(ErrorShortUnpinned, "This machine does not know the key of %s. Use a long invite.", host)
}

// ShortInvitation is an invite with a short code.
type ShortInvitation struct {
	Invitation
	Code        string // canonical, 6 symbols (core.FormatShortCode shows it)
	CodeExpires time.Time
}

// ShortRequest is the body of POST /p/v3/short.
type ShortRequest struct {
	V    int    `json:"v"`
	Op   string `json:"op"`
	Code string `json:"code"`
}

var shortRequestFields = []string{"v", "op", "code"}

// ShortAnswer is its answer: the token, or an error code.
type ShortAnswer struct {
	Token string `json:"token,omitempty"`
	Error string `json:"error,omitempty"`
}

var shortAnswerFields = []string{"token", "error"}

// ShortTransport carries one resolve to the machine at one of addrs, as
// JoinTransport carries a join request: check sees the server's node id
// before any byte of body is sent, and its error stops everything. A
// JoinTransport that also implements ShortTransport is used for short
// codes by the Joiner.
type ShortTransport interface {
	Resolve(ctx context.Context, addrs []string, check func(server string) error, body []byte) (JoinReply, error)
}

// ---- the admin ----

// drawCode draws a short code from the machine's randomness.
func (r *Rooms) drawCode() string {
	if r.shortDraw != nil {
		return r.shortDraw()
	}
	var b [core.ShortCodeLen]byte
	r.m.rand(b[:])
	return core.ShortCodeFromBytes(b)
}

// InviteShort issues an invite as Invite does, valid JoinInviteTTL, with
// a short code beside its token that resolves for ShortCodeTTL, in one
// transaction. At most store.MaxLiveCodes codes are live on this machine.
func (r *Rooms) InviteShort(ctx context.Context, room, role string, history bool, addrs []string) (ShortInvitation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	inv, text, err := r.draftInvite(room, role, history, addrs)
	if err != nil {
		return ShortInvitation{}, err
	}
	codeExp := inv.Created.Add(ShortCodeTTL)
	code, err := r.m.st.CreateShortInvite(ctx, inv, addrs, codeExp, r.drawCode)
	switch {
	case errors.Is(err, store.ErrTooManyCodes):
		return ShortInvitation{}, codedErr(ErrorRateLimited, "%d short codes are live on this machine already; "+
			"cancel one or wait until one is used or expires", store.MaxLiveCodes)
	case err != nil:
		return ShortInvitation{}, err
	}
	return ShortInvitation{Invitation: Invitation{Token: text, Expires: inv.Expires, Room: room, Role: inv.Role, History: history},
		Code: code, CodeExpires: codeExp}, nil
}

// CancelShort kills code at once and revokes its invite, in one
// transaction. If the code was used and the request it raised waits for a
// person, the code is dead but the request stays: decline it.
func (r *Rooms) CancelShort(ctx context.Context, code string) error {
	c, err := core.ParseShortCode(code)
	if err != nil {
		return userErr("%v", err)
	}
	inv, err := r.m.st.CancelShortCode(ctx, c, ReasonShortCancelled, r.m.now())
	switch {
	case errors.Is(err, store.ErrNotFound):
		return codedErr(ErrorNotFound, "no invite here has the code %s", core.FormatShortCode(c))
	case errors.Is(err, store.ErrInviteState) && inv.State == store.InviteAccepted && inv.Undecided():
		return codedErr(ErrorAlreadyDone, "the code %s is dead, but it was used and its request waits for a decision; "+
			"decline the request to refuse the join", core.FormatShortCode(c))
	case errors.Is(err, store.ErrInviteState):
		return nil // used and decided, revoked or expired: the code is dead
	}
	return err
}

// shortToken is the long token of a resolved invite, byte for byte as
// InviteShort made it: from this machine's key, the stored addresses and
// the secret.
func (r *Rooms) shortToken(res store.Resolved) (string, error) {
	b, err := hex.DecodeString(res.Invite.Secret)
	if err != nil || len(b) != core.TokenSecretBytes {
		return "", errors.New("short code: the invite's secret is malformed")
	}
	fp, _ := core.KeyFingerprint(r.m.ID)
	tok := core.Token{Fingerprint: fp}
	copy(tok.Secret[:], b)
	tok.Addrs, tok.Links = core.SplitAddrs(res.Addrs)
	return core.EncodeToken(tok)
}

func shortReply(status int, a ShortAnswer) JoinReply {
	b, _ := json.Marshal(a)
	return JoinReply{Status: status, Body: b}
}

// HandleShort answers one resolve. key is the requester's composite key
// as the TLS handshake proved it; source its address (the peer layer
// limits requests by source). In one transaction it charges the global
// candidate budget before any lookup, looks the code up, checks both
// expiries, binds the invite to key and marks the code used; a lost
// answer is given again only to the bound key. The code is never logged.
func (s *JoinServer) HandleShort(ctx context.Context, key *core.PublicKey, source string, body []byte) JoinReply {
	var q ShortRequest
	switch {
	case len(body) > MaxShortRequestSize:
		return shortReply(http.StatusBadRequest, ShortAnswer{Error: CodeBadRequest + ": too large"})
	case core.CheckStrictObject(body, shortRequestFields...) != nil || json.Unmarshal(body, &q) != nil:
		return shortReply(http.StatusBadRequest, ShortAnswer{Error: CodeBadRequest + ": not strict json"})
	case q.V != JoinVersion:
		return shortReply(http.StatusBadRequest, ShortAnswer{Error: CodeBadRequest + ": v"})
	case q.Op != ShortOpResolve:
		return shortReply(http.StatusBadRequest, ShortAnswer{Error: CodeBadRequest + ": op"})
	}
	if c, err := core.ParseShortCode(q.Code); err != nil || c != q.Code {
		return shortReply(http.StatusBadRequest, ShortAnswer{Error: CodeBadRequest + ": code"})
	}
	if key == nil || !core.ValidNode(key.NodeID()) {
		return shortReply(http.StatusNotFound, ShortAnswer{Error: CodeNoCode})
	}
	r := s.r
	res, wait, err := r.m.st.ResolveShortCode(ctx, q.Code, key.NodeID(), key.Bytes(), r.m.now, shortBudget)
	switch {
	case errors.Is(err, store.ErrShortBudget):
		rp := shortReply(http.StatusTooManyRequests, ShortAnswer{Error: CodeRateLimited})
		rp.RetryAfter = wait
		return rp
	case errors.Is(err, store.ErrNotFound):
		return shortReply(http.StatusNotFound, ShortAnswer{Error: CodeNoCode})
	case err != nil:
		return limited(http.StatusServiceUnavailable, CodeUnavailable, JoinRetry)
	}
	tok, err := r.shortToken(res)
	if err != nil {
		return limited(http.StatusServiceUnavailable, CodeUnavailable, JoinRetry)
	}
	return shortReply(http.StatusOK, ShortAnswer{Token: tok})
}

// ---- the joiner ----

// SetIntroducer sets the machine that resolves a short code given with
// no host (config.json introducer, "<node id>@host:port"): its full node
// id and where to reach it. An empty node clears it.
func (j *Joiner) SetIntroducer(node string, addrs []string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.introNode, j.introAddrs = node, slices.Clone(addrs)
	if node == "" {
		j.introAddrs = nil
	}
}

// setBook gives the joiner the address book, where members' addresses
// are learned (Surface does).
func (j *Joiner) setBook(b *AddrBook) {
	j.mu.Lock()
	j.book = b
	j.mu.Unlock()
}

// shortPins is who may resolve a code at: with at empty, the introducer
// at its addresses; otherwise, at (host:port, the default port added) and
// every machine this one pins that is known there: the introducer, a
// member of a room held here at an address the book holds for it, or
// the admin of a join recorded here at an address the join or the book
// holds. It never names a machine this one does not pin.
func (j *Joiner) shortPins(ctx context.Context, at string) (map[string]bool, []string, error) {
	j.mu.Lock()
	node, addrs, book := j.introNode, slices.Clone(j.introAddrs), j.book
	j.mu.Unlock()
	if at == "" {
		if node == "" || len(addrs) == 0 {
			return nil, nil, codedErr(ErrorShortUnpinned, "no introducer is configured on this machine; "+
				"give the host the code is for (CODE@host) or use a long invite")
		}
		return map[string]bool{node: true}, addrs, nil
	}
	hp, ok := core.ShortHost(at)
	if !ok {
		return nil, nil, userErr("%v", core.ErrShortHost)
	}
	pins := map[string]bool{}
	if node != "" && slices.Contains(addrs, hp) {
		pins[node] = true
	}
	known := func(n string, extra []string) {
		if n == "" || n == j.r.m.ID {
			return
		}
		if slices.Contains(extra, hp) || book != nil && slices.Contains(book.Addrs(n), hp) {
			pins[n] = true
		}
	}
	j.r.smu.Lock()
	current := make([]string, 0, len(j.r.current))
	for n := range j.r.current {
		current = append(current, n)
	}
	j.r.smu.Unlock()
	for _, n := range current {
		known(n, nil)
	}
	js, err := j.r.m.st.Joins(ctx, "")
	if err != nil {
		return nil, nil, err
	}
	for _, jn := range js {
		known(jn.Admin, jn.Addrs)
	}
	// One pinned key per address: if two are known there, the code could
	// go to the wrong one. The introducer, configured by name, wins;
	// otherwise the address is refused.
	if node != "" && pins[node] {
		pins = map[string]bool{node: true}
	}
	if len(pins) > 1 {
		return nil, nil, codedErr(ErrorShortUnpinned, "more than one machine this one knows is at %s; "+
			"use the introducer or a long invite", hp)
	}
	if len(pins) == 0 {
		return nil, nil, errShortUnpinned(hp)
	}
	return pins, []string{hp}, nil
}

// ResolveShort resolves code at the introducer (at empty) or at at,
// host[:port], where a machine this one pins must be known; it never
// dials a machine it does not pin, and sends nothing unless the server
// proves it holds a pinned key. It returns the long token, which names
// that same machine; the join then goes on as JoinPreview and JoinAccept.
// Errors: ErrShortNoCode, ErrShortUnsupported, short_unpinned and
// rate_limited.
func (j *Joiner) ResolveShort(ctx context.Context, code, at string) (string, error) {
	c, err := core.ParseShortCode(code)
	if err != nil {
		return "", userErr("%v", err)
	}
	pins, addrs, err := j.shortPins(ctx, at)
	if err != nil {
		return "", err
	}
	t, ok := j.t.(ShortTransport)
	if !ok {
		return "", ErrShortUnsupported
	}
	body, _ := json.Marshal(ShortRequest{V: JoinVersion, Op: ShortOpResolve, Code: c})
	var server string
	rp, err := t.Resolve(ctx, addrs, func(s string) error {
		if !pins[s] {
			return codedErr(ErrorShortUnpinned, "the machine at %s is not one this machine knows there; nothing was sent. "+
				"Use a long invite.", addrs[0])
		}
		server = s
		return nil
	}, body)
	if err != nil {
		return "", err
	}
	var a ShortAnswer
	strict := core.CheckStrictObject(rp.Body, shortAnswerFields...) == nil && json.Unmarshal(rp.Body, &a) == nil
	switch rp.Status {
	case http.StatusOK:
	case http.StatusNotFound:
		if strict && a.Error == CodeNoCode {
			return "", ErrShortNoCode
		}
		// A plain 404: the machine has no such route.
		return "", ErrShortUnsupported
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		secs := int64(math.Ceil(rp.RetryAfter.Seconds()))
		what := "is limiting lookups"
		if rp.Status == http.StatusServiceUnavailable {
			what = "could not look the code up just now"
		}
		return "", codedErr(ErrorRateLimited, "the machine that resolves short codes %s; try again in %d seconds", what, max(secs, 1))
	default:
		return "", userErr("the machine answered the short code with status %d", rp.Status)
	}
	if !strict || a.Token == "" {
		return "", userErr("the machine's answer to the short code is not strict json")
	}
	tok, err := core.DecodeToken(a.Token)
	if err != nil {
		return "", userErr("the machine answered the short code with a bad invite: %v", err)
	}
	// v1: the code resolves at the admin itself, so the token must name
	// the machine that answered, which this one pins.
	if fp, ok := core.KeyFingerprint(server); !ok || fp != tok.Fingerprint {
		return "", userErr("the machine answered the short code with an invite to another machine; use a long invite")
	}
	return a.Token, nil
}
