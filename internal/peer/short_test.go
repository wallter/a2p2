package peer

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

// shortH offers /p/v3/short: it answers no_code to every resolve and
// remembers the key the transport handed it.
type shortH struct {
	countH
	bodies atomic.Int64
	from   atomic.Value
}

func (h *shortH) HandleShort(_ context.Context, key *core.PublicKey, _ string, _ []byte) node.JoinReply {
	h.bodies.Add(1)
	if key != nil {
		h.from.Store(key.NodeID())
	}
	return node.JoinReply{Status: http.StatusNotFound, Body: []byte(`{"error":"no_code"}`)}
}

// pinned is a key check that accepts only want.
func pinned(want string) func(string) error {
	return func(got string) error {
		if got != want {
			return node.ErrWrongKey
		}
		return nil
	}
}

// A machine without the route answers the mux's plain 404, with no a2p2
// error body; the client hands that answer back as received, and the
// joiner reports short_unsupported, never no_code. A supporting machine's
// no_code always carries its JSON error body.
//
// Requirements: T3; PROTOCOL 5.4
func TestAShortCodeAgainstAMachineWithoutTheFeatureSaysUnsupported(t *testing.T) {
	ids, idj := newID(t), newID(t)
	old := &countH{} // the listener of a machine without short codes
	oldAddr := serve(t, ids, old, nil)
	c := NewJoinClient(idj)
	body := []byte(`{"v":3,"op":"resolve","code":"K7Q4MX"}`)
	rp, err := c.Resolve(bg, []string{oldAddr}, pinned(ids.NodeID()), body)
	if err != nil || rp.Status != http.StatusNotFound {
		t.Fatalf("old machine: %+v %v", rp, err)
	}
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(rp.Body, &e) == nil && e.Error != "" {
		t.Fatalf("old machine's 404 carries an a2p2 error body: %q", rp.Body)
	}
	j := node.NewJoiner(machine(t, idj), c, node.JoinerOpts{Name: "bee", Sleep: noSleep})
	j.SetIntroducer(ids.NodeID(), []string{oldAddr})
	if _, err := j.ResolveShort(bg, "K7Q-4MX", ""); !errors.Is(err, node.ErrShortUnsupported) {
		t.Fatalf("old machine: got %v, want short_unsupported", err)
	}

	idn := newID(t)
	h := &shortH{}
	addr := serve(t, idn, h, nil)
	j.SetIntroducer(idn.NodeID(), []string{addr})
	if _, err := j.ResolveShort(bg, "K7Q-4MX", ""); !errors.Is(err, node.ErrShortNoCode) {
		t.Fatalf("new machine: got %v, want short_no_code", err)
	}
	if got, _ := h.from.Load().(string); got != idj.NodeID() {
		t.Fatalf("the handler was given %q, not the joiner's TLS key", got)
	}
}

// A resolve to an address whose key is not the pinned one sends nothing:
// the key check inside the handshake stops it.
//
// Requirements: T3, T7
func TestAShortCodeIsSentOnlyToThePinnedKey(t *testing.T) {
	ids, idm, idj := newID(t), newID(t), newID(t)
	h := &shortH{}
	addr := serve(t, idm, h, nil)
	_, err := NewJoinClient(idj).Resolve(bg, []string{addr}, pinned(ids.NodeID()),
		[]byte(`{"v":3,"op":"resolve","code":"K7Q4MX"}`))
	if !errors.Is(err, node.ErrWrongKey) {
		t.Fatalf("got %v, want wrong_key", err)
	}
	if h.bodies.Load() != 0 {
		t.Fatal("a body reached the wrong machine")
	}
}

// The short route has the join route's source limits, charged before a
// body is read: a stranger's keys, each new, cannot resolve more than the
// opens of one source a minute.
//
// Requirements: T3; PROTOCOL 5.4
func TestShortRouteLimitsEachSourceAddressBeforeReadingTheBody(t *testing.T) {
	id := newID(t)
	h := &shortH{}
	addr := serve(t, id, h, nil)
	for i := 0; i <= node.OpensPerMinute; i++ {
		c := keyClient(t, newID(t))
		code, err := post(c, addr, pathShortV3, `{"v":3,"op":"resolve","code":"K7Q4MX"}`)
		want := 404
		if i == node.OpensPerMinute {
			want = 429
		}
		if err != nil || code != want {
			t.Fatalf("request %d: %d %v", i, code, err)
		}
	}
	if n := h.bodies.Load(); n != int64(node.OpensPerMinute) {
		t.Fatalf("bodies handed over: %d", n)
	}
}

// shortJoinH serves both the join exchange and short codes of a real
// join server.
type shortJoinH struct{ *joinH }

func (h shortJoinH) HandleShort(ctx context.Context, key *core.PublicKey, source string, body []byte) node.JoinReply {
	return h.js.HandleShort(ctx, key, source, body)
}

// Over real TLS on loopback: a code issued on the admin is resolved by a
// joiner that pins the admin as its introducer, and the join then runs
// as a long token's, approved by the admin's person; the admin's request
// names the code.
//
// Requirements: T3, P3; PROTOCOL 5.4
func TestAShortCodeOverTLSEndsInAnApprovedJoin(t *testing.T) {
	ida, idb := newID(t), newID(t)
	a, b := machine(t, ida), machine(t, idb)
	h := shortJoinH{&joinH{js: node.NewJoinServer(a)}}
	addr := serve(t, ida, h, nil)
	room, err := a.CreateRoom(bg, "team")
	if err != nil {
		t.Fatal(err)
	}
	inv, err := a.InviteShort(bg, room, node.RoleMember, false, []string{addr})
	if err != nil {
		t.Fatal(err)
	}
	j := node.NewJoiner(b, NewJoinClient(idb), node.JoinerOpts{Name: "bee", Sleep: noSleep})
	j.SetIntroducer(ida.NodeID(), []string{addr})
	tok, err := j.ResolveShort(bg, core.FormatShortCode(inv.Code), "")
	if err != nil || tok != inv.Token {
		t.Fatalf("resolve: %v (token equal: %v)", err, tok == inv.Token)
	}
	p, err := j.JoinPreview(bg, tok, false)
	if err != nil || p.Room != room || p.Role != node.RoleMember {
		t.Fatalf("preview: %+v %v", p, err)
	}
	if o, err := j.JoinAccept(bg, tok, p.ID, 0, false); err != nil || o.State != node.JoinStateAccepted {
		t.Fatalf("accept: %+v %v", o, err)
	}
	qs, err := a.Requests(bg)
	if err != nil || len(qs) != 1 || qs[0].Node != idb.NodeID() || qs[0].ShortCode != inv.Code {
		t.Fatalf("requests: %+v %v", qs, err)
	}
}

// A resolve body over the route's bound is refused before it is read.
//
// Requirements: T3; PROTOCOL 5.4
func TestShortRouteRefusesOversizeBodies(t *testing.T) {
	id := newID(t)
	h := &shortH{}
	addr := serve(t, id, h, nil)
	c := keyClient(t, newID(t))
	big := `{"v":3,"op":"resolve","code":"` + strings.Repeat("A", node.MaxShortRequestSize) + `"}`
	if code, err := post(c, addr, pathShortV3, big); err != nil || code != 413 {
		t.Fatalf("oversize resolve: %d %v", code, err)
	}
	if h.bodies.Load() != 0 {
		t.Fatal("an oversize body reached the handler")
	}
}

// ilinkShortFake is a link server's node that also offers short codes,
// as the daemon's handler does.
type ilinkShortFake struct {
	*ilinkFake
	shorts atomic.Int64
}

func (f *ilinkShortFake) HandleShort(context.Context, *core.PublicKey, string, []byte) node.JoinReply {
	f.shorts.Add(1)
	return node.JoinReply{Status: http.StatusOK, Body: []byte(`{"token":"x"}`)}
}

// The inspectable link never offers short codes, even when its node does:
// the code and the token would be readable there (D83).
//
// Requirements: T3; PROTOCOL 5.4
func TestTheInspectableLinkDoesNotResolveShortCodes(t *testing.T) {
	f := &ilinkShortFake{ilinkFake: newILinkFake()}
	s, err := NewILinkServer(newID(t), f)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{ILinkRoutePath + "short", pathShortV3} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodPost, p, strings.NewReader(`{"v":3,"op":"resolve","code":"K7Q4MX"}`)))
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s: %d", p, w.Code)
		}
	}
	if f.shorts.Load() != 0 {
		t.Fatal("the link handed a resolve to the node")
	}
}

// Past a source's bodies-read budget, a resolve is refused 429 before its
// body is read: the handler sees only the bodies within the budget.
//
// Requirements: T3; PROTOCOL 5.4
func TestShortRouteRefusesPastTheReadBudgetBeforeReadingTheBody(t *testing.T) {
	saved := joinReads
	joinReads = 3
	t.Cleanup(func() { joinReads = saved })
	id := newID(t)
	h := &shortH{}
	addr := serve(t, id, h, nil)
	c := keyClient(t, newID(t))
	for i := 0; i < 3; i++ {
		if code, err := post(c, addr, pathShortV3, `{}`); err != nil || code != 404 {
			t.Fatalf("within the budget %d: %d %v", i, code, err)
		}
	}
	big := `{"v":3,"op":"resolve","code":"` + strings.Repeat("A", 100) + `"}`
	if code, err := post(c, addr, pathShortV3, big); err != nil || code != 429 {
		t.Fatalf("past the budget: %d %v", code, err)
	}
	if n := h.bodies.Load(); n != 3 {
		t.Fatalf("bodies handed over: %d", n)
	}
}
