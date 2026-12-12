package web

import (
	"net/http"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

// allowSetup gives a setup permission for room, for one named machine.
func (e *env) allowSetup(t *testing.T, room string) node.AllowanceView {
	t.Helper()
	ask := node.AllowAsk{Room: room, Machines: []string{strings.Repeat("ab", 32)}, Listen: "192.0.2.1:7423"}
	o, err := e.s.OfferAllow(e.ctx, ask)
	if err != nil {
		t.Fatal(err)
	}
	v, err := e.s.GiveAllow(e.ctx, ask, o.Allowance.Expires, o.Text)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// A permission's record is dismissed from the page only with its exact
// Origin, and the page has no route that gives or stops one (D98).
func TestPageDismissesAPermissionOnlyFromItself(t *testing.T) {
	e := setup(t)
	r, err := e.s.CreateRoom(e.ctx, "team")
	if err != nil {
		t.Fatal(err)
	}
	p := e.allowSetup(t, r.ID)
	body := map[string]any{"id": p.ID, "rev": p.Rev}
	for what, set := range map[string]func(*http.Request){"no Origin": nil,
		"another origin": func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:1") }} {
		if c, b := e.do(t, "POST", "/api/permission/dismiss", body, set); c == 200 {
			t.Fatalf("%s: %d %s", what, c, b)
		}
	}
	isNew := func() bool { ps := e.state(t).Status.Permissions; return len(ps) == 1 && ps[0].New }
	if !isNew() {
		t.Fatal("dismissed by a refused call")
	}
	for _, path := range []string{"/api/allow/setup", "/api/permission/setup", "/api/permission/stop", "/v2/allow/setup"} {
		if c, _ := e.do(t, "POST", path, body, origin); c == 200 {
			t.Fatalf("the page serves %s", path)
		}
	}
	if c, b := e.do(t, "POST", "/api/permission/dismiss", body, origin); c != 200 || isNew() {
		t.Fatalf("from the page: %d %s", c, b)
	}
}
