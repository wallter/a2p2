package door

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/grants"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/store"
)

const (
	origin = "https://box.example.ts.net"
	owner  = "me@example.com"
	iPhone = "Mozilla/5.0 (iPhone; CPU iPhone OS 19_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/19.1 Mobile/15E148 Safari/604.1"
)

type env struct {
	t    *testing.T
	d    *Door
	s    *node.Surface
	st   *store.Store
	path string
	h    http.Handler
	mu   sync.Mutex
	at   time.Time
	far  *farComputer
	hold chan struct{} // if set, the operation sessions waits for it or for its end
}

// farComputer allows this one see and write.
type farComputer struct {
	id     string
	calls  []remote.Request
	result json.RawMessage // instead of a status
}

func (f *farComputer) Call(_ context.Context, _ string, q remote.Request) (remote.Reply, error) {
	f.calls = append(f.calls, q)
	if f.result != nil {
		return remote.Reply{Result: f.result}, nil
	}
	return remote.Reply{Result: json.RawMessage(`{"node":"` + f.id + `","may":["see","write"]}`)}, nil
}

func (e *env) now() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.at
}

func (e *env) pass(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.at = e.at.Add(d)
}

func newEnv(t *testing.T) *env {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a2p2.db")
	st, err := store.OpenTest(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := &env{t: t, st: st, path: path, at: time.Now(), far: &farComputer{id: strings.Repeat("ab", 48)}}
	m := node.NewMachine(st, core.DeriveKey(make([]byte, 32)), node.MachineOpts{Now: e.now})
	rooms, err := node.OpenRooms(t.Context(), m)
	if err != nil {
		t.Fatal(err)
	}
	e.s, err = node.OpenSurface(t.Context(), m, rooms, node.SurfaceOpts{Name: "box", OnGrants: func() {
		if e.d != nil {
			e.d.GrantsChanged()
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.s.Close)
	host := localapi.RemoteHost(e.s, "t", nil)
	host.Now = e.now
	sessions := host.Handlers["sessions"]
	host.Handlers["sessions"] = func(ctx context.Context, a remote.Ask) (remote.Done, error) {
		if e.hold == nil {
			return sessions(ctx, a)
		}
		e.hold <- struct{}{}
		<-ctx.Done()
		return remote.Done{Result: "too late"}, nil
	}
	others := remote.NewComputers(t.Context(), m.ID, e.far, func() []remote.Known { return []remote.Known{{ID: e.far.id, Name: "studio"}} })
	e.d = New(t.Context(), Opts{Self: m.ID, Grants: e.s.Grants(), Remote: remote.NewDoor(host, remote.Known{ID: m.ID, Name: "box"}, others),
		Listen: func(addr string) (net.Listener, error) { return net.Listen("tcp", addr) }})
	set, err := grants.CheckDoor(origin, owner)
	if err != nil {
		t.Fatal(err)
	}
	e.h = e.d.handler(set)
	return e
}

// phone is a browser that comes through Tailscale Serve.
type phone struct {
	e             *env
	cookie, token string
	header        map[string]string // on top of what Serve and the browser send; "" leaves one out
	host          string
}

func (e *env) phone() *phone { return &phone{e: e, host: "box.example.ts.net"} }

func (p *phone) do(method, path string, body any) (int, string) {
	p.e.t.Helper()
	var in io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			p.e.t.Fatal(err)
		}
		in = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, "http://"+p.host+path, in)
	all := map[string]string{loginHeader: owner, "X-Forwarded-For": "100.64.1.2", "User-Agent": iPhone}
	if method == "POST" {
		all["Origin"], all["Sec-Fetch-Site"], all["Content-Type"] = origin, "same-origin", "application/json"
	}
	if p.token != "" {
		all["Authorization"] = "Bearer " + p.token
	}
	for k, v := range p.header {
		all[k] = v
	}
	for k, v := range all {
		if v != "" {
			r.Header.Set(k, v)
		}
	}
	if p.cookie != "" {
		r.AddCookie(&http.Cookie{Name: cookieName, Value: p.cookie})
	}
	w := httptest.NewRecorder()
	p.e.h.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.Name != cookieName || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" {
			p.e.t.Errorf("cookie %v", c)
		}
		p.cookie = c.Value
	}
	return w.Code, w.Body.String()
}

func (p *phone) ask(fresh bool) signinReply {
	p.e.t.Helper()
	c, b := p.do("POST", "/api/door", map[string]bool{"new": fresh})
	var r signinReply
	if err := json.Unmarshal([]byte(b), &r); c != 200 || err != nil {
		p.e.t.Fatalf("sign-in: %d %s", c, b)
	}
	return r
}

// allow is what a2p2 allow device does.
func (e *env) allow(code string, may ...string) (grants.View, string, error) {
	ask := grants.Ask{Code: code, May: may}
	until, text, err := e.s.Grants().Offer(e.t.Context(), ask)
	if err != nil {
		return grants.View{}, "", err
	}
	g, err := e.s.Grants().Give(e.t.Context(), ask, until, text)
	return g, text, err
}

func (p *phone) tab() {
	p.e.t.Helper()
	p.token = ""
	c, b := p.do("POST", "/api/session", map[string]string{})
	var r struct{ Session string }
	if err := json.Unmarshal([]byte(b), &r); c != 200 || err != nil {
		p.e.t.Fatalf("session: %d %s", c, b)
	}
	p.token = r.Session
}

func (e *env) signedIn(may ...string) (*phone, grants.View) {
	e.t.Helper()
	p := e.phone()
	g, _, err := e.allow(p.ask(true).Code, may...)
	if err != nil {
		e.t.Fatal(err)
	}
	p.tab()
	return p, g
}

func (e *env) here(op string) string  { return "/api/remote/" + e.s.MachineID() + "/" + op }
func (e *env) there(op string) string { return "/api/remote/" + e.far.id + "/" + op }
