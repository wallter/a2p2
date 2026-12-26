package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/remote"
)

// otherComputer is a Link to one computer; the first fail calls end in an error
// after they were done.
type otherComputer struct {
	serve  remote.Serve
	rights func(context.Context, string) ([]remote.Right, error)
	fail   int
	calls  []remote.Request
	left   time.Duration // the last call had
}

func (o *otherComputer) Call(ctx context.Context, _ string, q remote.Request) (remote.Reply, error) {
	o.calls = append(o.calls, q)
	if end, ok := ctx.Deadline(); ok {
		o.left = time.Until(end)
	}
	r := o.serve(ctx, "here", q)
	if o.fail > 0 {
		o.fail--
		return remote.Reply{}, remote.ErrUnreachable
	}
	return r, nil
}

// withOther gives the page of e another computer whose person lets it do may.
func withOther(t *testing.T, e *env, may ...remote.Right) (*env, *otherComputer) {
	t.Helper()
	there := open(t, 7, nil)
	h := localapi.RemoteHost(there.s, "t", nil)
	h.Rights = func(context.Context, string) ([]remote.Right, error) { return may, nil }
	link := &otherComputer{serve: remote.NewServe(h), rights: h.Rights}
	e.web.others = remote.NewComputers(t.Context(), e.id, link, func() []remote.Known {
		return []remote.Known{{ID: there.id, Name: "there"}}
	})
	return there, link
}

func TestThePageReachesExactlyTheOperationsOfRemoteControl(t *testing.T) {
	t.Parallel()
	e := setup(t)
	there, link := withOther(t, e, remote.See, remote.Write)
	path := "/api/remote/" + there.id + "/"
	for _, op := range remote.Ops {
		right, wrong := "GET", "POST"
		if op.Acts {
			right, wrong = wrong, right
		}
		if c, b := e.do(t, wrong, path+op.Name, map[string]any{}, origin); c != 400 || !strings.Contains(string(b), "cannot ask this") {
			t.Errorf("%s %s: %d %s", wrong, op.Name, c, b)
		}
		target, body := path+op.Name, any(nil)
		if right == "POST" {
			body = map[string]any{"agent": "x"}
			if op.Needs == remote.Write {
				body = map[string]any{"key": "k", "agent": "x"}
			}
		} else {
			target += "?agent=x"
		}
		if c, b := e.do(t, right, target, body, origin); c != 400 || !strings.Contains(string(b), "cannot set") {
			t.Errorf("a field that %s does not have: %d %s", op.Name, c, b)
		}
	}
	for _, name := range []string{"confirm", "allow/remote", "room/files", "stop", "inbox", "seen", "Status", "remote"} {
		for _, method := range []string{"GET", "POST"} {
			if c, _ := e.do(t, method, path+name, map[string]any{"key": "k"}, origin); c < 400 {
				t.Errorf("%s %s answered %d", method, name, c)
			}
		}
	}
	send := map[string]any{"text": "hi", "key": "k"}
	if c, _ := e.do(t, "POST", path+"send", send, nil); c != 400 {
		t.Errorf("a write without the page's Origin: %d", c)
	}
	if c, _ := e.do(t, "POST", path+"send", map[string]any{"text": "hi"}, origin); c != 400 {
		t.Errorf("a write without a key: %d", c)
	}
	res := httptest.NewRecorder()
	e.web.handler().ServeHTTP(res, httptest.NewRequest("GET", "http://127.0.0.1"+path+"status", nil))
	if res.Code == 200 {
		t.Error("answered without a session")
	}
	if len(link.calls) != 0 {
		t.Fatalf("a refused request went out: %+v", link.calls)
	}
	var st localapi.RemoteStatus
	if c, b := e.do(t, "GET", path+"status", nil, nil); c != 200 || json.Unmarshal(b, &st) != nil || st.Node != there.id {
		t.Fatalf("status: %d %s", c, b)
	}
	var list localapi.ComputersResp
	if c, b := e.do(t, "GET", "/api/remote", nil, nil); c != 200 || json.Unmarshal(b, &list) != nil || len(list.Computers) != 1 ||
		list.Computers[0].State != remote.StateReady || len(list.Computers[0].May) != 2 {
		t.Fatalf("list: %d %s", c, b)
	}
}

func TestAWriteRepeatedAfterALostAnswerIsDoneOnceAtTheOtherComputer(t *testing.T) {
	t.Parallel()
	e := setup(t)
	there, link := withOther(t, e, remote.See, remote.Write)
	link.fail = 1
	body := map[string]any{"room": there.s.LocalRoom(), "text": "once", "key": "draft 1"}
	for i, want := range []int{http.StatusBadGateway, 200, 200} {
		if c, b := e.do(t, "POST", "/api/remote/"+there.id+"/send", body, origin); c != want {
			t.Fatalf("try %d: %d %s", i, c, b)
		}
	}
	h, _, err := there.s.Page(t.Context(), "", "local", "", "", 10, nil, nil)
	if err != nil || len(h) != 1 || h[0].From != there.s.HumanID() {
		t.Fatalf("%d messages there: %+v %v", len(h), h, err)
	}
	if k := link.calls[0].Key; k == "draft 1" || k != link.calls[2].Key {
		t.Fatalf("keys %+v", link.calls)
	}
}

func TestATabNeverWritesToAnotherComputerThanItsOwn(t *testing.T) {
	t.Parallel()
	e := setup(t)
	there, link := withOther(t, e, remote.See, remote.Write)
	gone := strings.Repeat("ab", 48) // and the one that is left bears its id as a name
	e.web.others = remote.NewComputers(t.Context(), e.id, link, func() []remote.Known {
		return []remote.Known{{ID: there.id, Name: gone}}
	})
	for _, name := range []string{gone, gone[:8], there.id[:8]} {
		c, b := e.do(t, "POST", "/api/remote/"+name+"/send", map[string]any{"text": "a draft", "key": "k"}, origin)
		if c != 400 || !strings.Contains(string(b), "shares no room") {
			t.Errorf("%.12s: %d %s", name, c, b)
		}
	}
	if len(link.calls) != 0 {
		t.Fatalf("sent to another computer: %+v", link.calls)
	}
}

func TestAComputerThatOnlyLetsThePageReadRefusesAWrite(t *testing.T) {
	t.Parallel()
	e := setup(t)
	there, _ := withOther(t, e, remote.See)
	c, b := e.do(t, "POST", "/api/remote/"+there.id+"/send", map[string]any{"text": "hi", "key": "k"}, origin)
	if c != http.StatusForbidden || !strings.Contains(string(b), "does not let this computer write") || !strings.Contains(string(b), `"not_allowed"`) {
		t.Fatalf("%d %s", c, b)
	}
}

func TestThePageOfAnotherComputer(t *testing.T) {
	t.Parallel()
	runScenario(t, "remote")
}
