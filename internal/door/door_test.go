package door

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/store"
)

func TestTheDoorAnswersOnlyItsOwnNameItsPageAndItsOwner(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	good, _ := e.signedIn("see", "write")
	send := map[string]any{"text": "hi", "key": "k"}
	for what, c := range map[string]struct {
		host   string
		header map[string]string
		reads  bool // a read is refused too
		why    string
	}{
		"another Host":                   {"evil.example", nil, true, "it was sent to"},
		"the loopback address":           {"127.0.0.1:7424", nil, true, "it was sent to"},
		"the Host with a port":           {"box.example.ts.net:8443", nil, true, "it was sent to"},
		"the Host in X-Forwarded-Host":   {"localhost", map[string]string{"X-Forwarded-Host": "box.example.ts.net"}, true, "it was sent to"},
		"another Origin":                 {"", map[string]string{"Origin": "https://other.example.ts.net"}, true, "Origin"},
		"the Origin with http":           {"", map[string]string{"Origin": "http://box.example.ts.net"}, true, "Origin"},
		"no Origin on a write":           {"", map[string]string{"Origin": ""}, false, "Origin"},
		"another site of the same owner": {"", map[string]string{"Sec-Fetch-Site": "same-site"}, false, "Sec-Fetch-Site"},
		"another login":                  {"", map[string]string{loginHeader: "you@example.com"}, true, "login"},
		"the login in capitals":          {"", map[string]string{loginHeader: "ME@example.com"}, true, "login"},
		"no login":                       {"", map[string]string{loginHeader: ""}, true, "no login"},
		"the public Funnel":              {"", map[string]string{funnelHeader: "?1"}, true, "Funnel"},
	} {
		p := *good
		p.header = c.header
		if c.host != "" {
			p.host = c.host
		}
		if code, b := p.do("POST", e.here("send"), send); code != http.StatusForbidden || b != "refused\n" {
			t.Errorf("%s, a write: %d %s", what, code, b)
		}
		if e.d.why == "" || !strings.Contains(e.d.why, c.why) {
			t.Errorf("%s: the person here reads %q", what, e.d.why)
		}
		for _, path := range []string{"/", "/style.css", e.here("status")} {
			if code, b := p.do("GET", path, nil); (code == http.StatusForbidden) != c.reads {
				t.Errorf("%s, GET %s: %d %s", what, path, code, b)
			}
		}
	}
	if code, b := good.do("POST", e.here("send"), send); code != 200 {
		t.Fatalf("the page itself: %d %s", code, b)
	}
}

func TestADoorWithoutAnOwnerStillRefusesFunnelAndOtherNames(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	set, err := node.CheckDoor("https://a2p2.example.net:8443/", "")
	if err != nil || set.Origin != "https://a2p2.example.net:8443" {
		t.Fatalf("%+v %v", set, err)
	}
	e.h = e.d.handler(set)
	p := e.phone()
	p.host = "a2p2.example.net:8443"
	p.header = map[string]string{loginHeader: "", "Origin": set.Origin}
	if r := p.ask(true); r.State != stateWaiting {
		t.Errorf("%+v", r)
	}
	p.header[funnelHeader] = "?1"
	if c, _ := p.do("GET", "/", nil); c != http.StatusForbidden {
		t.Errorf("Funnel: %d", c)
	}
}

func TestThePhoneShowsACodeAndIsInAfterTheYes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := e.phone()
	if c, b := p.do("GET", "/?computer=x", nil); c != 200 || !strings.Contains(b, "a2p2 allow device") || strings.Contains(b, "/app.js") {
		t.Fatalf("before: %d %s", c, b)
	}
	r := p.ask(true)
	if r.State != stateWaiting || len(r.Code) != 7 || r.Seconds < 590 || p.ask(false).Code != r.Code || p.ask(true).Code != r.Code {
		t.Fatalf("%+v", r)
	}
	if c, _ := p.do("POST", "/api/session", map[string]string{}); c != 401 {
		t.Errorf("a token before the yes: %d", c)
	}
	g, text, err := e.allow(strings.ToLower(strings.ReplaceAll(r.Code, "-", " ")), "see", "write")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"iPhone, Safari, from 100.64.1.2", "write as you until", "each computer that allows this one", "30 days without use", "shows this code"} {
		if !strings.Contains(text, w) {
			t.Errorf("offered without %q:\n%s", w, text)
		}
	}
	if g.Kind != store.GrantDevice || strings.Contains(g.Who, p.cookie) || !strings.Contains(g.Title, "device ") {
		t.Errorf("%+v", g)
	}
	if r := p.ask(false); r.State != stateIn {
		t.Fatalf("after: %+v", r)
	}
	if c, _ := p.do("GET", "/", nil); c != http.StatusSeeOther {
		t.Errorf("the plain address: %d", c)
	}
	if c, b := p.do("GET", "/?computer="+e.s.MachineID(), nil); c != 200 || !strings.Contains(b, "/app.js") {
		t.Errorf("the page: %d %s", c, b)
	}
}

func TestACodeIsRefusedWhenWrongExpiredOrUsedBefore(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := e.phone()
	code := p.ask(true).Code
	refused := func(what, code string) {
		t.Helper()
		if _, _, err := e.allow(code, "see"); err == nil || !strings.Contains(err.Error(), "no device waits with this code") {
			t.Errorf("%s: %v", what, err)
		}
	}
	refused("wrong", "AAA-AAA")
	refused("empty but for signs", "--")
	e.pass(node.DeviceWait)
	refused("expired", code)
	if r := p.ask(false); r.State != stateOut {
		t.Errorf("the phone still shows %+v", r)
	}
	code = p.ask(true).Code
	if _, _, err := e.allow(code, "see"); err != nil {
		t.Fatal(err)
	}
	refused("used before", code)

	// Offered to two terminals: only the first yes counts.
	q := e.phone()
	ask := node.GrantAsk{Code: q.ask(true).Code, May: []string{"see"}}
	until, text, err := e.s.Grants().Offer(t.Context(), ask)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Grants().Give(t.Context(), ask, until, text); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Grants().Give(t.Context(), ask, until, text); err == nil {
		t.Error("the second yes counted")
	}
}

func TestASixthDeviceDoesNotWait(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	codes := map[string]bool{}
	for range node.MaxDevicesWaiting {
		codes[e.phone().ask(true).Code] = true
	}
	late := e.phone()
	if r := late.ask(true); r.State != stateFull || late.cookie != "" || len(codes) != node.MaxDevicesWaiting {
		t.Fatalf("%+v, cookie %q, %d codes", r, late.cookie, len(codes))
	}
	e.pass(node.DeviceWait)
	if r := late.ask(true); r.State != stateWaiting {
		t.Errorf("after ten minutes: %+v", r)
	}
}

func TestTheCookieAloneAndTheTokenOfAnotherDeviceGetNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a, _ := e.signedIn("see", "write")
	b, _ := e.signedIn("see", "write")
	for what, p := range map[string]*phone{
		"the cookie without a token":  {e: e, host: a.host, cookie: a.cookie},
		"the token without a cookie":  {e: e, host: a.host, token: a.token},
		"the token of another device": {e: e, host: a.host, cookie: a.cookie, token: b.token},
		"a made-up token":             {e: e, host: a.host, cookie: a.cookie, token: "x"},
	} {
		for _, path := range []string{"/api/state?check=1", "/api/remote", e.here("status"), e.there("status")} {
			if c, _ := p.do("GET", path, nil); c != 401 {
				t.Errorf("%s, %s: %d", what, path, c)
			}
		}
		for _, path := range []string{e.here("send"), "/api/door/out"} {
			if c, _ := p.do("POST", path, map[string]any{"text": "x", "key": "k"}); c != 401 {
				t.Errorf("%s, %s: %d", what, path, c)
			}
		}
	}
	for _, p := range []*phone{a, b} {
		if c, body := p.do("GET", e.here("status"), nil); c != 200 {
			t.Errorf("still in: %d %s", c, body)
		}
	}
}

func TestADeviceIsOutOnceStoppedExpiredUnusedOrSignedOut(t *testing.T) {
	t.Parallel()
	for what, end := range map[string]func(*env, *phone, node.GrantView) error{
		"stopped": func(e *env, _ *phone, g node.GrantView) error {
			_, err := e.s.Grants().Stop(e.t.Context(), g.ID)
			return err
		},
		"expired":            func(e *env, _ *phone, _ node.GrantView) error { e.pass(node.GrantDefault); return nil },
		"unused for a while": func(e *env, _ *phone, _ node.GrantView) error { e.pass(node.DeviceUnused); return nil },
		"signed out": func(e *env, p *phone, _ node.GrantView) error {
			q := *p
			if c, b := q.do("POST", "/api/door/out", map[string]any{}); c != 200 || q.cookie != "" {
				e.t.Errorf("sign out: %d %s, cookie %q", c, b, q.cookie)
			}
			return nil
		},
	} {
		e := newEnv(t)
		p, g := e.signedIn("see", "write")
		if err := end(e, p, g); err != nil {
			t.Fatal(err)
		}
		if c, _ := p.do("GET", e.here("status"), nil); c != 401 {
			t.Errorf("%s: a call answers %d", what, c)
		}
		if c, _ := p.do("POST", "/api/session", map[string]string{}); c != 401 {
			t.Errorf("%s: the cookie buys a token: %d", what, c)
		}
		if c, b := p.do("GET", "/", nil); c != 200 || !strings.Contains(b, "a2p2 allow device") {
			t.Errorf("%s: the page: %d", what, c)
		}
	}
}

func TestADeviceThatIsUsedStaysInPastThirtyDays(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p, _ := e.signedIn("see")
	for range 3 {
		e.pass(node.DeviceUnused - time.Hour)
		if c, b := p.do("GET", e.there("status"), nil); c != 200 {
			t.Fatalf("%d %s", c, b)
		}
	}
	e.pass(4 * 24 * time.Hour) // past its 90 days
	if c, _ := p.do("GET", e.there("status"), nil); c != 401 {
		t.Errorf("after its last day: %d", c)
	}
}

func TestACallThatWaitsEndsWithThePermission(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.hold = make(chan struct{})
	p, g := e.signedIn("see")
	got := make(chan int, 1)
	began := time.Now()
	go func() { c, _ := p.do("GET", e.here("sessions"), nil); got <- c }()
	<-e.hold
	if _, err := e.s.Grants().Stop(t.Context(), g.ID); err != nil {
		t.Fatal(err)
	}
	if c := <-got; c != 401 || time.Since(began) > remote.Timeout/2 {
		t.Errorf("%d after %v", c, time.Since(began))
	}
}

func TestADeviceDoesWhatItsRightsSayHereAndAtTheOthers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	reader, _ := e.signedIn("see")
	writer, g := e.signedIn("see", "write")
	send := map[string]any{"room": e.s.LocalRoom(), "text": "from the phone", "key": "k"}
	may := func(p *phone, path string) string {
		_, b := p.do("GET", path, nil)
		var st struct{ May []string }
		_ = json.Unmarshal([]byte(b), &st)
		return strings.Join(st.May, ",")
	}
	for _, at := range []func(string) string{e.here, e.there} {
		if r, w := may(reader, at("status")), may(writer, at("status")); r != "see" || w != "see,write" {
			t.Errorf("%s: the reader may %q, the writer %q", at(""), r, w)
		}
		if c, b := reader.do("POST", at("send"), send); c != http.StatusForbidden || !strings.Contains(b, "read here, not write") {
			t.Errorf("the reader writes: %d %s", c, b)
		}
		for range 2 {
			if c, b := writer.do("POST", at("send"), send); c != 200 {
				t.Errorf("the writer writes: %d %s", c, b)
			}
		}
	}
	h, _, err := e.s.Page(t.Context(), "", "local", "", "", 10, nil, nil)
	if err != nil || len(h) != 1 || h[0].From != e.s.HumanID() {
		t.Errorf("%d messages here: %+v %v", len(h), h, err)
	}
	var sent []string
	for _, q := range e.far.calls {
		if q.Op == "send" {
			sent = append(sent, q.Key)
		}
	}
	if len(sent) != 2 || sent[0] != sent[1] || sent[0] == "k" {
		t.Errorf("writes at the other computer: %v", sent)
	}
	_, list := reader.do("GET", "/api/remote", nil)
	if strings.Contains(list, "write") || strings.Index(list, e.s.MachineID()) > strings.Index(list, e.far.id) || !strings.Contains(list, "studio") {
		t.Errorf("the reader's list: %s", list)
	}
	if c, b := writer.do("GET", "/api/remote/"+strings.Repeat("cd", 48)+"/status", nil); c != 400 {
		t.Errorf("a computer that shares no room: %d %s", c, b)
	}
	ls, err := e.s.Grants().Log(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	here, there := false, false
	for _, l := range ls {
		if l.Op == "send" && l.ID == g.ID && l.Result == remote.ResultOK {
			if !strings.Contains(l.Computer, "iPhone, Safari") {
				t.Errorf("the log names %q", l.Computer)
			}
			at := strings.Contains(l.About, "studio")
			here, there = here || !at, there || at
		}
	}
	if !here || !there {
		t.Errorf("the log misses a write: %+v", ls)
	}
}
