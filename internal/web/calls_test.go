package web

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func TestThePageServesNoCallOfTheLocalAPIThatIsNotOnItsList(t *testing.T) {
	t.Parallel()
	e := setup(t)
	calls := localapi.Calls(e.s, localapi.Info{})
	served := map[string]bool{"POST /api/session": true, "POST /api/seen": true, "POST /api/ack": true} // the page's own
	for _, c := range pageCalls {
		if calls[c.call] == nil {
			t.Errorf("%s: the local API has no call %q", c.route, c.call)
		}
		served[c.route] = true
	}
	for name := range maps.Keys(calls) {
		for _, path := range []string{"/api/" + name, localapi.Prefix + name} {
			for method, body := range map[string]any{"GET": nil, "POST": map[string]any{}} {
				if served[method+" "+path] {
					continue
				}
				if c, b := e.do(t, method, path, body, origin); c != http.StatusNotFound && c != http.StatusMethodNotAllowed {
					t.Errorf("the page serves %s %s: %d %s", method, path, c, b)
				}
			}
		}
	}
}

// Every field that a request of the socket may hold and the page's list does
// not name is refused, in any case of its letters, and changes nothing.
func TestARequestOfThePageHoldsOnlyTheFieldsOfItsList(t *testing.T) {
	t.Parallel()
	e := setup(t)
	requests := map[string]any{"history": localapi.HistoryReq{}, "thread": localapi.ThreadReq{}, "trace": localapi.IDReq{},
		"send": localapi.SendReq{}, "confirm": localapi.ConfirmReq{}, "allow/dismiss": localapi.AllowDismissReq{}, "room/files": localapi.RoomFilesReq{}, "sessions": localapi.Empty{}}
	try := func(c pageCall, field string) {
		t.Helper()
		method, path, _ := strings.Cut(c.route, " ")
		var body any
		if method == "GET" {
			path += "?" + url.Values{field: {"x"}}.Encode()
		} else {
			body = map[string]any{"text": "must not be sent", field: "x"}
			if c.call != "send" {
				body = map[string]any{field: "x"}
			}
		}
		if code, b := e.do(t, method, path, body, origin); code != 400 || !strings.Contains(string(b), "the page cannot set ") {
			t.Errorf("%s with %q: %d %s", c.route, field, code, b)
		}
	}
	never := []string{"agent", "files", "names", "replaces", "choices", "allow_secret", "client_ref", "skipped", "from", "after", "max_bytes"}
	for _, c := range pageCalls {
		listed := strings.Fields(c.fields)
		for _, f := range never {
			if slices.Contains(listed, f) {
				t.Errorf("%s lists %q", c.route, f)
			}
		}
		var known []string
		rt := reflect.TypeOf(requests[c.call])
		for i := range rt.NumField() {
			name, _, _ := strings.Cut(rt.Field(i).Tag.Get("json"), ",")
			known = append(known, name)
		}
		for _, f := range listed {
			if !slices.Contains(known, f) {
				t.Errorf("%s lists %q, which the call does not take", c.route, f)
			}
			try(c, strings.ToUpper(f))
		}
		for _, f := range append(known, "agent", "Agent", "listen", "session", "hook", "signal") {
			if !slices.Contains(listed, f) {
				try(c, f)
			}
		}
	}
	if _, b := e.do(t, "GET", "/api/history?room=local", nil, nil); strings.Contains(string(b), "must not be sent") {
		t.Errorf("a refused send was sent: %s", b)
	}
}

func TestAPageRequestActsForThePersonHoweverItsBodyIsMade(t *testing.T) {
	t.Parallel()
	e := setup(t)
	bob := e.agent(t, "bob")
	for _, body := range []string{`null`, `[]`, `"x"`, `{}`, `{"text":"x","agent":"` + bob + `"}`, `{"text":"x","text":5}`, `{"text":"x","\u0061gent":"` + bob + `"}`} {
		if c, b := e.do(t, "POST", "/api/send", json.RawMessage(body), nil); c != 400 {
			t.Errorf("%s: %d %s", body, c, b)
		}
	}
	if c, b := e.do(t, "POST", "/api/send", map[string]any{"text": "mine", "to": []string{bob}}, nil); c != 200 {
		t.Fatalf("send: %d %s", c, b)
	}
	in, err := e.s.Inbox(e.ctx, bob, "", node.InboxOpts{})
	if err != nil || len(in.Entries) != 1 || in.Entries[0].From != e.s.HumanID() {
		t.Fatalf("sent as another: %+v %v", in.Entries, err)
	}
}

func TestEveryDecisionOfThePageNeedsItsExactOrigin(t *testing.T) {
	t.Parallel()
	e := setup(t)
	n := 0
	for _, c := range pageCalls {
		if !c.decision {
			continue
		}
		n++
		for what, set := range map[string]func(*http.Request){"none": nil, "another port": func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:1") }} {
			code, b := e.do(t, "POST", strings.TrimPrefix(c.route, "POST "), map[string]any{}, set)
			if code != 403 && (code != 400 || !strings.Contains(string(b), "exact Origin")) {
				t.Errorf("%s with origin %s: %d %s", c.route, what, code, b)
			}
		}
	}
	if n != 3 {
		t.Errorf("%d calls are decisions, want confirm, dismiss and room-files", n)
	}
}

func TestEveryPostOfThePageHasTheSmallLimit(t *testing.T) {
	t.Parallel()
	e := setup(t)
	for _, c := range pageCalls {
		if path, ok := strings.CutPrefix(c.route, "POST "); ok {
			if code, b := e.do(t, "POST", path, map[string]string{"text": strings.Repeat("a", maxBody)}, origin); code != 413 {
				t.Errorf("%s: %d %s", path, code, b)
			}
		}
	}
}

func TestABodyWithMoreThanOneValueIsRefusedBeforeAnythingIsDone(t *testing.T) {
	t.Parallel()
	e := setup(t)
	for tail, want := range map[string]int{strings.Repeat(" ", maxBody): 413, `{"text":"b"}`: 400, "x": 400} {
		code, b := e.do(t, "POST", "/api/send", nil, func(r *http.Request) {
			body := `{"text":"must not be sent"}` + tail
			r.Body, r.ContentLength = io.NopCloser(strings.NewReader(body)), int64(len(body))
			r.Header.Set("Content-Type", "application/json")
		})
		if code != want {
			t.Errorf("a send with %d bytes after it: %d %s, want %d", len(tail), code, b, want)
		}
	}
	if _, b := e.do(t, "GET", "/api/history", nil, nil); strings.Contains(string(b), "must not be sent") {
		t.Errorf("sent all the same: %s", b)
	}
}

func TestAQueryThatCannotBeReadIsRefusedAndALimitMayHaveZerosInFront(t *testing.T) {
	t.Parallel()
	e := setup(t)
	for q, want := range map[string]int{"limit=05": 200, "limit=x": 400, "room=local&agent=%ZZ": 400} {
		if code, b := e.do(t, "GET", "/api/history?"+q, nil, nil); code != want {
			t.Errorf("history?%s: %d %s, want %d", q, code, b, want)
		}
	}
}

// Another tab can show a newer text of the question between the send of an
// answer and its report.
func TestAnAnswerReportsHandledOnlyTheVersionItAnswered(t *testing.T) {
	t.Parallel()
	e, alice := setupFiles(t)
	q, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: "team", Text: "deploy a?", Choices: []string{"yes", "no"}, To: []string{e.s.HumanID()}})
	if err != nil {
		t.Fatal(err)
	}
	old := e.state(t).Questions[0].Version
	if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: "team", Text: "deploy b?", Replaces: q.ID}); err != nil {
		t.Fatal(err)
	}
	now := e.state(t).Questions
	if len(now) != 1 || now[0].Version == old {
		t.Fatalf("the new text: %+v", now)
	}
	r := httptest.NewRequest("POST", "/api/send", nil)
	id, _ := json.Marshal(q.ID)
	out := e.web.replied(r, fields{"reply_to": id}, localapi.SendResp{ReplyVersion: old}).(localapi.SendResp)
	if len(out.Notes) != 1 || len(e.state(t).Questions) != 1 {
		t.Errorf("an answer to the first text settled the second: %+v", out)
	}
}

// The page draws notes of a send as text next to the box (composer.js).
func TestASendOfThePageSaysWhoMayNotReadItSoon(t *testing.T) {
	t.Parallel()
	e := setup(t)
	bob := e.agent(t, "bob")
	c, b := e.do(t, "POST", "/api/send", map[string]any{"text": "hi", "to": []string{"nobody", bob}}, nil)
	var sent localapi.SendResp
	if c != 200 || json.Unmarshal(b, &sent) != nil || !strings.Contains(strings.Join(sent.Notes, " "), "nobody") {
		t.Fatalf("send to an agent nobody registered: %d %s", c, b)
	}
}
