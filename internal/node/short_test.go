package node

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// Resolve is the in-memory transport of POST /p/v3/short, as Join is of
// the join route: check sees the server's key before the body is handed
// over, and the server is given the caller's key.
func (l joinLink) Resolve(ctx context.Context, addrs []string, check func(string) error, body []byte) (JoinReply, error) {
	jn := l.net
	for _, a := range addrs {
		jn.mu.Lock()
		n, down := jn.at[a], jn.down[a]
		jn.mu.Unlock()
		if n == nil || down {
			continue
		}
		if err := check(n.id); err != nil {
			return JoinReply{}, err
		}
		jn.mu.Lock()
		jn.bodies[a]++
		s := jn.srv[n.r]
		if s == nil {
			s = NewJoinServer(n.r)
			s.SetName(n.name)
			jn.srv[n.r] = s
		}
		jn.mu.Unlock()
		return s.HandleShort(ctx, l.from.key.Public(), "src-"+l.from.name, slices.Clone(body)), nil
	}
	return JoinReply{}, errUnreachable
}

// plainLink is a machine without the route: the mux's plain 404.
type plainLink struct{ joinLink }

func (l plainLink) Resolve(ctx context.Context, addrs []string, check func(string) error, body []byte) (JoinReply, error) {
	for _, a := range addrs {
		l.net.mu.Lock()
		n := l.net.at[a]
		l.net.mu.Unlock()
		if n == nil {
			continue
		}
		if err := check(n.id); err != nil {
			return JoinReply{}, err
		}
		return JoinReply{Status: http.StatusNotFound, Body: []byte("404 page not found\n")}, nil
	}
	return JoinReply{}, errUnreachable
}

// joinOnly is a transport with no short route at all.
type joinOnly struct{ l joinLink }

func (o joinOnly) Join(ctx context.Context, addrs []string, check func(string) error, body []byte) (JoinReply, error) {
	return o.l.Join(ctx, addrs, check, body)
}

func (n *lnode) inviteShort(room string) ShortInvitation {
	n.t.Helper()
	inv, err := n.r.InviteShort(context.Background(), room, RoleMember, false, []string{addrOf(n)})
	if err != nil {
		n.t.Fatalf("%s invite --short: %v", n.name, err)
	}
	return inv
}

// pinning is b's joiner with a as its introducer.
func pinning(jn *joinNet, b, a *lnode) *Joiner {
	j := b.joiner(jn)
	j.SetIntroducer(a.id, []string{addrOf(a)})
	return j
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var ue *UserError
	if !errors.As(err, &ue) || ue.CodeOf() != code {
		t.Fatalf("error %v, want code %s", err, code)
	}
}

func (jn *joinNet) heardAt(addr string) int {
	jn.mu.Lock()
	defer jn.mu.Unlock()
	return jn.bodies[addr]
}

// A code resolves only at a machine the joiner already pins: the
// introducer, a member of a room held here, or the admin of a join
// recorded here, known at that address. At any other address nothing is
// dialled; a machine at a pinned address that is not the pinned one is
// sent nothing.
func TestAShortCodeResolvesOnlyOverPinnedTLSToAMachineTheJoinerAlreadyPins(t *testing.T) {
	ctx := context.Background()
	clock := lclock()
	a, b, c, d := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "c", clock), newLNode(t, "d", clock)
	jn := newJoinNet()
	jn.serve(a)
	jn.serve(c)
	room := a.create("team")
	code := a.inviteShort(room).Code

	j := b.joiner(jn)
	if _, err := j.ResolveShort(ctx, code, ""); err == nil {
		t.Fatal("resolved with no introducer")
	} else {
		wantCode(t, err, ErrorShortUnpinned)
	}
	_, err := j.ResolveShort(ctx, code, addrOf(a))
	wantCode(t, err, ErrorShortUnpinned)
	if jn.heardAt(addrOf(a)) != 0 {
		t.Fatal("an unpinned machine was sent the code")
	}
	// An introducer whose address another machine answers at: nothing is
	// sent to it.
	j.SetIntroducer(a.id, []string{addrOf(c)})
	_, err = j.ResolveShort(ctx, code, "")
	wantCode(t, err, ErrorShortUnpinned)
	if jn.heardAt(addrOf(c)) != 0 {
		t.Fatal("the machine at the introducer's address was sent the code")
	}
	// The introducer, by default and by its address.
	j.SetIntroducer(a.id, []string{addrOf(a)})
	tok, err := j.ResolveShort(ctx, core.FormatShortCode(code), "")
	if err != nil || mustToken(t, tok).Fingerprint != fingerprintOf(a.id) {
		t.Fatalf("resolve at the introducer: %q %v", tok, err)
	}
	tok2, err := j.ResolveShort(ctx, code, "a.test:7443")
	if err != nil || tok2 != tok {
		t.Fatalf("resolve at the introducer's address: %v", err)
	}
	// d pins a as the admin of a join recorded there (an earlier long
	// token), then as a member of a room it holds, by the book.
	jd := d.joiner(jn)
	joinRoom(t, jn, a, d, room, RoleMember, false)
	code2 := a.inviteShort(room).Code
	if _, err := jd.ResolveShort(ctx, code2, addrOf(a)); err != nil {
		t.Fatalf("resolve at a recorded join's admin: %v", err)
	}
	// c is not pinned by d (no shared room, no join): refused.
	_, err = jd.ResolveShort(ctx, a.inviteShort(room).Code, addrOf(c))
	wantCode(t, err, ErrorShortUnpinned)
	if jn.heardAt(addrOf(c)) != 0 {
		t.Fatal("c was sent a code")
	}
	// A member of a held room at an address the book holds: a is a member
	// of room on d; the book places it at a second address.
	jn.serveAt("a2.test:7443", a)
	book := NewAddrBook()
	book.Learn(a.id, []string{"a2.test:7443"}, *clock)
	jd.setBook(book)
	if _, err := jd.ResolveShort(ctx, a.inviteShort(room).Code, "a2.test:7443"); err != nil {
		t.Fatalf("resolve at a member's address from the book: %v", err)
	}
}

func fingerprintOf(node string) [core.TokenFPBytes]byte {
	fp, _ := core.KeyFingerprint(node)
	return fp
}

// Resolving binds the invite to the resolver's key: another machine with
// the token is refused bad_secret, as after a first open.
func TestAResolvedShortCodeBindsTheInviteToTheResolvingKey(t *testing.T) {
	ctx := context.Background()
	clock := lclock()
	a, b, c := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "c", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	tok, err := pinning(jn, b, a).ResolveShort(ctx, a.inviteShort(room).Code, "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.joiner(jn).JoinPreview(ctx, tok, false)
	var refused *JoinRefused
	if !errors.As(err, &refused) || refused.Code != CodeBadSecret {
		t.Fatalf("another key with the token: %v", err)
	}
	if p := b.preview(b.joiner(jn), tok); p.Room != room {
		t.Fatalf("the bound key's preview: %+v", p)
	}
}

// After resolve the join is the long token's: preview, accept, the
// admin's person approving (the request says it came from the code), and
// the room held on the joiner.
func TestAShortCodeEndsInTheSameJoinAsItsLongToken(t *testing.T) {
	ctx := context.Background()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	inv := a.inviteShort(room)
	if inv.CodeExpires != clock.Add(ShortCodeTTL) || inv.Expires != clock.Add(JoinInviteTTL) {
		t.Fatalf("lives: %+v", inv)
	}
	j := pinning(jn, b, a)
	tok, err := j.ResolveShort(ctx, inv.Code, "")
	if err != nil || tok != inv.Token {
		t.Fatalf("resolve gave %q, %v; want the invite's token byte for byte", tok, err)
	}
	b.preview(j, tok)
	if o := b.accept(j, tok, 0); o.State != JoinStateAccepted {
		t.Fatalf("accept: %+v", o)
	}
	q := a.onlyRequest(room)
	if q.ShortCode != inv.Code || q.Node != b.id {
		t.Fatalf("request: %+v", q)
	}
	a.confirm(q.ID)
	wantOutcome(t, b.resume(j, time.Minute), JoinStateSigned, "")
	wantNodes(t, "members", b.state(room).Members, a.id, b.id)
}

// The global candidate budget is charged before any lookup: once spent by
// wrong guesses, even the right code from its rightful joiner is refused
// 429 until a candidate is free, and a new server (a restart) does not
// refill it.
func TestEveryCandidateCodeIsChargedBeforeLookup(t *testing.T) {
	ctx := context.Background()
	clock := lclock()
	a, b, c := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "c", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	code := a.inviteShort(room).Code
	jc := pinning(jn, c, a)
	wrong := 0
	for i := 0; wrong < ShortBudgetBurst; i++ {
		guess := core.ShortCodeFromBytes([core.ShortCodeLen]byte{byte(i), byte(i >> 5), 3, 4, 5, 6})
		if guess == code {
			continue
		}
		_, err := jc.ResolveShort(ctx, guess, "")
		if !errors.Is(err, ErrShortNoCode) {
			t.Fatalf("guess %d: %v", wrong, err)
		}
		wrong++
	}
	jb := pinning(jn, b, a)
	_, err := jb.ResolveShort(ctx, code, "")
	wantCode(t, err, ErrorRateLimited)
	jn.mu.Lock()
	jn.srv = map[*Rooms]*JoinServer{}
	jn.mu.Unlock()
	rp := NewJoinServer(a.r).HandleShort(ctx, b.key.Public(), "src", []byte(`{"v":3,"op":"resolve","code":"`+code+`"}`))
	if rp.Status != http.StatusTooManyRequests || rp.RetryAfter <= 0 {
		t.Fatalf("after a restart: %d %s", rp.Status, rp.Body)
	}
	*clock = clock.Add(time.Minute / ShortBudgetPerMinute)
	if _, err := jb.ResolveShort(ctx, code, ""); err != nil {
		t.Fatalf("once a candidate is free: %v", err)
	}
}

// A cancelled code is dead at once, and so is its invite: before resolve
// the code finds nothing; after it, the token is refused as revoked.
func TestACancelledCodeIsDeadAtOnce(t *testing.T) {
	ctx := context.Background()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	j := pinning(jn, b, a)
	code := a.inviteShort(room).Code
	if err := a.r.CancelShort(ctx, core.FormatShortCode(code)); err != nil {
		t.Fatal(err)
	}
	if _, err := j.ResolveShort(ctx, code, ""); !errors.Is(err, ErrShortNoCode) {
		t.Fatalf("resolve after cancel: %v", err)
	}
	code = a.inviteShort(room).Code
	tok, err := j.ResolveShort(ctx, code, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.r.CancelShort(ctx, code); err != nil {
		t.Fatal(err)
	}
	_, err = j.JoinPreview(ctx, tok, false)
	var refused *JoinRefused
	if !errors.As(err, &refused) || refused.Code != CodeBadSecret && refused.Code != CodeRevoked {
		t.Fatalf("preview after cancel: %v", err)
	}
	if _, err := j.ResolveShort(ctx, code, ""); !errors.Is(err, ErrShortNoCode) {
		t.Fatalf("again after cancel: %v", err)
	}
	wantCode(t, a.r.CancelShort(ctx, "ZZZ-ZZZ"), ErrorNotFound)
	if qs := a.requests(room); len(qs) != 0 {
		t.Fatalf("requests: %+v", qs)
	}
	// After accept: the waiting request fails with the cancel, and the
	// joiner is told the invite was revoked.
	code = a.inviteShort(room).Code
	if tok, err = j.ResolveShort(ctx, code, ""); err != nil {
		t.Fatal(err)
	}
	b.preview(j, tok)
	if o := b.accept(j, tok, 0); o.State != JoinStateAccepted {
		t.Fatalf("accept: %+v", o)
	}
	a.onlyRequest(room)
	if err := a.r.CancelShort(ctx, code); err != nil {
		t.Fatal(err)
	}
	if qs := a.requests(room); len(qs) != 0 {
		t.Fatalf("a request of a cancelled code waits: %+v", qs)
	}
	wantOutcome(t, b.resume(j, time.Minute), JoinStateRefused, CodeRevoked)
}

// Two invites never hold one code: a drawn code that is held is drawn
// again, at most 8 times, and 16 codes may be live at once.
func TestTwoInvitesNeverHoldTheSameCode(t *testing.T) {
	ctx := context.Background()
	clock := lclock()
	a := newLNode(t, "a", clock)
	room := a.create("team")
	draws := []string{"AAAAAA", "AAAAAA", "AAAAAA", "BBBBBB"}
	a.r.shortDraw = func() string {
		c := draws[0]
		if len(draws) > 1 {
			draws = draws[1:]
		}
		return c
	}
	if c1, c2 := a.inviteShort(room).Code, a.inviteShort(room).Code; c1 != "AAAAAA" || c2 != "BBBBBB" {
		t.Fatalf("codes %s %s", c1, c2)
	}
	if _, err := a.r.InviteShort(ctx, room, RoleMember, false, []string{addrOf(a)}); !errors.Is(err, store.ErrCodeCollision) {
		t.Fatalf("eight held draws: %v", err)
	}
	a.r.shortDraw = nil
	seen := map[string]bool{"AAAAAA": true, "BBBBBB": true}
	for range store.MaxLiveCodes - 2 {
		c := a.inviteShort(room).Code
		if seen[c] {
			t.Fatalf("code %s twice", c)
		}
		seen[c] = true
	}
	_, err := a.r.InviteShort(ctx, room, RoleMember, false, []string{addrOf(a)})
	wantCode(t, err, ErrorRateLimited)
}

// A machine without the route answers a plain 404, which is unsupported,
// not no_code; a transport with no short route at all is the same.
func TestAShortCodeAgainstAMachineWithoutTheFeatureSaysUnsupported(t *testing.T) {
	ctx := context.Background()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	code := a.inviteShort(room).Code
	for name, tr := range map[string]JoinTransport{"plain 404": plainLink{joinLink{jn, b}}, "no route": joinOnly{joinLink{jn, b}}} {
		j := NewJoiner(b.r, tr, JoinerOpts{Name: "b"})
		j.SetIntroducer(a.id, []string{addrOf(a)})
		if _, err := j.ResolveShort(ctx, code, ""); !errors.Is(err, ErrShortUnsupported) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A supporting machine's no_code always carries its body.
	if _, err := pinning(jn, b, a).ResolveShort(ctx, "ZZZZZZ", ""); !errors.Is(err, ErrShortNoCode) {
		t.Fatalf("no_code: %v", err)
	}
}

// A lost answer: the same resolve from the bound key gets the same token
// within the code's life; any other key gets no_code, and so does the
// bound key once the code's life is over.
func TestALostResolveAnswerIsGivenAgainOnlyToTheBoundKey(t *testing.T) {
	ctx := context.Background()
	clock := lclock()
	a, b, c := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "c", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	code := a.inviteShort(room).Code
	jb := pinning(jn, b, a)
	t1, err := jb.ResolveShort(ctx, code, "")
	if err != nil {
		t.Fatal(err)
	}
	*clock = clock.Add(time.Minute)
	t2, err := jb.ResolveShort(ctx, code, "")
	if err != nil || t2 != t1 {
		t.Fatalf("again: %v, same %v", err, t2 == t1)
	}
	if _, err := pinning(jn, c, a).ResolveShort(ctx, code, ""); !errors.Is(err, ErrShortNoCode) {
		t.Fatalf("another key: %v", err)
	}
	*clock = clock.Add(ShortCodeTTL)
	if _, err := jb.ResolveShort(ctx, code, ""); !errors.Is(err, ErrShortNoCode) {
		t.Fatalf("after the code's life: %v", err)
	}
}

// Malformed resolve bodies are refused before the budget or a lookup.
func TestShortResolveRefusesMalformedBodies(t *testing.T) {
	ctx := context.Background()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	s := NewJoinServer(a.r)
	for _, body := range []string{``, `{}`, `{"v":2,"op":"resolve","code":"K7Q4MX"}`, `{"v":3,"op":"open","code":"K7Q4MX"}`,
		`{"v":3,"op":"resolve","code":"k7q-4mx"}`, `{"v":3,"op":"resolve","code":"K7Q4MX","code":"K7Q4MX"}`,
		fmt.Sprintf(`{"v":3,"op":"resolve","code":"K7Q4MX","pad":"%0300d"}`, 0)} {
		if rp := s.HandleShort(ctx, b.key.Public(), "src", []byte(body)); rp.Status != http.StatusBadRequest {
			t.Errorf("%q: %d %s", body, rp.Status, rp.Body)
		}
	}
}
