package web

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func TestStaticAssetsAndHeaders(t *testing.T) {
	t.Parallel()
	e := setup(t)
	paths := []string{"/", "/mark.svg", "/style.css", "/conversation.css", "/panels.css"}
	for _, s := range pageScripts(t) {
		paths = append(paths, "/"+s)
	}
	if files, _ := fs.Glob(assets, "static/*"); len(files) != len(paths) {
		t.Fatalf("index.html loads %v, static has %v", paths, files)
	}
	for _, p := range paths {
		resp, err := http.Get(e.srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || len(b) == 0 || strings.Contains(string(b), tok) {
			t.Fatalf("%s: status %d len %d", p, resp.StatusCode, len(b))
		}
		for k, v := range map[string]string{"Content-Security-Policy": "default-src 'self'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'",
			"X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "Cache-Control": "no-store"} {
			if resp.Header.Get(k) != v {
				t.Errorf("%s %s = %q", p, k, resp.Header.Get(k))
			}
		}
		if resp.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Error("CORS header emitted")
		}
	}
}

func TestAuthHostOrigin(t *testing.T) {
	t.Parallel()
	e := setup(t)
	if c, _ := e.do(t, "GET", "/api/state", nil, func(r *http.Request) { r.Header.Del("Authorization") }); c != 401 {
		t.Errorf("no token: %d", c)
	}
	if c, _ := e.do(t, "GET", "/api/state", nil, func(r *http.Request) { r.Header.Set("Authorization", "Bearer nope") }); c != 401 {
		t.Errorf("wrong token: %d", c)
	}
	if c, _ := e.do(t, "GET", "/api/state", nil, func(r *http.Request) { r.Host = "evil.example:80" }); c != 403 {
		t.Errorf("bad host: %d", c)
	}
	if c, _ := e.do(t, "GET", "/", nil, func(r *http.Request) { r.Host = "evil.example" }); c != 403 {
		t.Errorf("bad host on static: %d", c)
	}
	if c, _ := e.do(t, "GET", "/api/state", nil, func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") }); c != 403 {
		t.Errorf("bad origin: %d", c)
	}
	if c, _ := e.do(t, "GET", "/api/state", nil, func(r *http.Request) { r.Header.Set("Origin", "http://"+r.Host) }); c != 200 {
		t.Errorf("matching origin: %d", c)
	}
	if c, _ := e.do(t, "GET", "/api/state", nil, func(r *http.Request) { r.Host = "localhost:1234" }); c != 200 {
		t.Errorf("localhost host: %d", c)
	}
	if c, _ := e.do(t, "POST", "/api/confirm", map[string]any{"id": "x", "approve": true}, func(r *http.Request) { r.Header.Del("Authorization") }); c != 401 {
		t.Errorf("confirm without token: %d", c)
	}
}

func TestMutationShape(t *testing.T) {
	t.Parallel()
	e := setup(t)
	body := map[string]string{"text": "x"}
	if c, _ := e.do(t, "POST", "/api/send", body, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }); c < 400 {
		t.Errorf("non-JSON POST accepted: %d", c)
	}
	if c, _ := e.do(t, "GET", "/api/send", nil, nil); c < 400 {
		t.Errorf("GET on mutation route accepted: %d", c)
	}
	if c, _ := e.do(t, "GET", "/api/confirm", nil, nil); c < 400 {
		t.Errorf("GET on confirm accepted: %d", c)
	}
	if c, _ := e.do(t, "POST", "/api/send", map[string]string{"text": strings.Repeat("a", maxBody+10)}, nil); c != 413 {
		t.Errorf("oversized body: %d", c)
	}
}

func TestSendAsHuman(t *testing.T) {
	t.Parallel()
	e := setup(t)
	bob := e.agent(t, "bob")
	c, b := e.do(t, "POST", "/api/send", map[string]any{"room": "local", "text": "hello bob", "to": []string{bob}}, nil)
	if c != 200 {
		t.Fatalf("send: %d %s", c, b)
	}
	var m localapi.SendResp
	json.Unmarshal(b, &m)
	if !slices.Equal(m.To, []string{bob}) {
		t.Errorf("sent to %v, want %s", m.To, bob)
	}
	if _, b = e.do(t, "POST", "/api/send", map[string]any{"room": "local", "text": "news"}, nil); !strings.Contains(string(b), "do not see it") {
		t.Errorf("a room post without a note on whom it does not reach: %s", b)
	}
	_, hb := e.do(t, "GET", "/api/history?room=local", nil, nil)
	if !strings.Contains(string(hb), "hello bob") || !strings.Contains(string(hb), e.s.HumanID()) {
		t.Errorf("history: %s", hb)
	}
	in, _ := e.s.Inbox(e.ctx, bob, "", node.InboxOpts{})
	if len(in.Entries) != 1 || in.Entries[0].Text != "hello bob" || in.Entries[0].From != e.s.HumanID() {
		t.Errorf("bob inbox: %+v", in)
	}
	if c, _ := e.do(t, "GET", "/api/trace?id="+m.ID, nil, nil); c != 200 {
		t.Errorf("trace: %d", c)
	}
	if c, _ := e.do(t, "GET", "/api/thread?id="+m.ID, nil, nil); c != 200 {
		t.Errorf("thread: %d", c)
	}
	if c, _ := e.do(t, "POST", "/api/send", map[string]any{"text": "x", "room": "nowhere"}, nil); c != 400 {
		t.Errorf("unknown room: %d", c)
	}
}

func TestQuestionAnswerFlow(t *testing.T) {
	t.Parallel()
	e := setup(t)
	alice := e.agent(t, "alice")
	q, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Text: "deploy?", Choices: []string{"yes", "no"}, To: []string{e.s.HumanID()}})
	if err != nil {
		t.Fatal(err)
	}
	st := e.state(t)
	if len(st.Questions) != 1 || st.Questions[0].ID != q.ID || len(st.Questions[0].Choices) != 2 {
		t.Fatalf("questions: %+v", st.Questions)
	}
	if c, b := e.do(t, "POST", "/api/send", map[string]any{"text": "yes", "reply_to": q.ID}, nil); c != 200 {
		t.Fatalf("answer: %d %s", c, b)
	}
	if a, err := e.s.Ack(e.ctx, e.s.HumanID(), q.ID, ""); err != nil || !a.Already {
		t.Errorf("the answer did not report the question handled: %+v %v", a, err)
	}
	in, _ := e.s.Inbox(e.ctx, alice, "", node.InboxOpts{})
	if len(in.Entries) != 1 || in.Entries[0].Parent != q.ID || in.Entries[0].Text != "yes" || in.Entries[0].From != e.s.HumanID() {
		t.Errorf("alice inbox: %+v", in)
	}
	if st := e.state(t); len(st.Questions) != 0 || len(st.Unread) != 0 {
		t.Errorf("question still unread: %+v %+v", st.Questions, st.Unread)
	}
}

func TestHostileStringsAreInert(t *testing.T) {
	t.Parallel()
	e := setup(t)
	evil := "<img src=x onerror=alert(1)>"
	_, _ = e.s.Register(e.ctx, "test", evil, "")
	if c, _ := e.do(t, "POST", "/api/send", map[string]any{"room": "local", "text": evil}, nil); c != 200 {
		t.Fatalf("send: %d", c)
	}
	_, b := e.do(t, "GET", "/api/history?room=local", nil, nil)
	var h struct{ Entries []localapi.Entry }
	if err := json.Unmarshal(b, &h); err != nil || len(h.Entries) != 1 || h.Entries[0].Text != evil {
		t.Fatalf("round trip: %v %s", err, b)
	}
	_, b = e.do(t, "GET", "/api/state", nil, nil)
	if !json.Valid(b) || bytes.Contains(b, []byte("<img")) {
		t.Errorf("state not escaped: %s", b)
	}
}

func TestNoUnsafeDOMSinks(t *testing.T) {
	t.Parallel()
	jsFiles, err := fs.Glob(assets, "static/*.js")
	if err != nil {
		t.Fatal(err)
	}
	htmlFiles, err := fs.Glob(assets, "static/*.html")
	if err != nil {
		t.Fatal(err)
	}
	files := append(jsFiles, htmlFiles...)
	if len(files) < 5 {
		t.Fatalf("expected at least 5 static JS/HTML assets, got %v", files)
	}
	for _, f := range files {
		b, err := assets.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		s := strings.ToLower(string(b))
		for _, bad := range []string{"innerhtml", "outerhtml", "insertadjacenthtml", "document.write", "eval(", "new function", " onclick", " onerror", " onload", "javascript:"} {
			if strings.Contains(s, bad) {
				t.Errorf("%s contains %q", f, bad)
			}
		}
	}
}

func TestPageApprovesAndDeclinesRequestsNamingExactlyWhatIsApproved(t *testing.T) {
	admin := setup(t)
	room, err := admin.s.CreateRoom(admin.ctx, "team")
	if err != nil {
		t.Fatal(err)
	}
	joiner := open(t, 2, admin)
	other := open(t, 3, admin)
	joinRequest(t, admin, joiner, room.ID, node.RoleMember)
	st := admin.state(t)
	if len(st.Requests) != 1 || !strings.Contains(st.Requests[0].Text, node.Fingerprint(joiner.id)) ||
		st.Requests[0].Node != joiner.id || st.Requests[0].Fingerprint != node.Fingerprint(joiner.id) || len(st.Alerts) != 1 {
		t.Fatalf("requests = %+v alerts = %+v", st.Requests, st.Alerts)
	}
	q := st.Requests[0]

	if c, b := admin.do(t, "POST", "/api/confirm", map[string]any{"id": q.ID, "approve": true, "text": q.Text}, nil); c != 400 {
		t.Fatalf("confirm without an Origin: %d %s", c, b)
	}
	if c, b := admin.do(t, "POST", "/api/confirm", map[string]any{"id": q.ID, "approve": true, "text": q.Text},
		func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:1") }); c == 200 {
		t.Fatalf("confirm from another origin: %d %s", c, b)
	}
	if c, b := admin.do(t, "POST", "/api/confirm", map[string]any{"id": q.ID, "approve": true, "text": "add machine ffffffff"}, origin); c != 400 {
		t.Fatalf("confirm naming something else: %d %s", c, b)
	}
	if c, b := admin.do(t, "POST", "/api/confirm", map[string]any{"id": "nope", "approve": true, "text": q.Text}, origin); c != 400 {
		t.Fatalf("confirm of nothing: %d %s", c, b)
	}

	for _, approve := range []bool{true, false} {
		if c, b := admin.do(t, "POST", "/api/confirm", map[string]any{"id": q.ID, "approve": approve}, origin); c != 400 ||
			!strings.Contains(string(b), "text") {
			t.Fatalf("confirm (approve %v) without the text: %d %s", approve, c, b)
		}
	}
	c, b := admin.do(t, "POST", "/api/confirm", map[string]any{"id": q.ID, "approve": true, "text": q.Text}, origin)
	var cf localapi.ConfirmResp
	if c != 200 || json.Unmarshal(b, &cf) != nil || cf.State != store.RequestApproved {
		t.Fatalf("approve: %d %s", c, b)
	}

	for _, approve := range []bool{true, false} {
		if c, b := admin.do(t, "POST", "/api/confirm", map[string]any{"id": q.ID, "approve": approve, "text": q.Text}, origin); c != 400 ||
			!strings.Contains(string(b), "no such request is waiting") {
			t.Fatalf("retry (approve %v) after the approval: %d %s", approve, c, b)
		}
	}
	joinRequest(t, admin, other, room.ID, node.RoleMember)
	q = admin.state(t).Requests[0]
	c, b = admin.do(t, "POST", "/api/confirm", map[string]any{"id": q.ID, "approve": false, "text": q.Text}, origin)
	if c != 200 || json.Unmarshal(b, &cf) != nil || cf.State != store.RequestDeclined {
		t.Fatalf("decline: %d %s", c, b)
	}
	info, _ := admin.s.RoomList(admin.ctx, room.ID)
	if len(info[0].Members) != 2 {
		t.Fatalf("members after approve and decline: %+v", info[0].Members)
	}
	if st := admin.state(t); len(st.Requests) != 0 || len(st.Status.Rooms) != 2 {
		t.Fatalf("after: %+v", st)
	}
}

func TestPageAsksASecondApprovalBeforeSigningWhenNotCaughtUp(t *testing.T) {
	t.Parallel()
	admin := setup(t)
	room, err := admin.s.CreateRoom(admin.ctx, "team")
	if err != nil {
		t.Fatal(err)
	}
	joiner := open(t, 2, admin)
	joinRequest(t, admin, joiner, room.ID, node.RoleMember)
	q := admin.state(t).Requests[0]
	if c, b := admin.do(t, "POST", "/api/confirm", map[string]any{"id": q.ID, "approve": true, "text": q.Text}, origin); c != 200 {
		t.Fatalf("approve the join: %d %s", c, b)
	}
	admin = admin.restart(t)
	if _, err := admin.s.Remove(admin.ctx, room.ID, joiner.id); err != nil {
		t.Fatal(err)
	}
	q = admin.state(t).Requests[0]
	c, b := admin.do(t, "POST", "/api/confirm", map[string]any{"id": q.ID, "approve": true, "text": q.Text}, origin)
	var cf localapi.ConfirmResp
	if c != 200 || json.Unmarshal(b, &cf) != nil || cf.State != store.RequestFailed || cf.Reason != node.ReasonNotCaughtUp {
		t.Fatalf("first approval: %d %s", c, b)
	}
	if got, err := admin.st.GetRequest(admin.ctx, q.ID); err != nil || got.State != store.RequestPending {
		t.Fatalf("after the first approval the request is %+v %v, want pending", got, err)
	}
	c, b = admin.do(t, "POST", "/api/confirm", map[string]any{"id": q.ID, "approve": true, "text": q.Text, "not_caught_up_ok": true}, origin)
	if c != 200 || json.Unmarshal(b, &cf) != nil || cf.State != store.RequestApproved {
		t.Fatalf("second approval: %d %s", c, b)
	}
	if got, err := admin.st.GetRequest(admin.ctx, q.ID); err != nil || !got.NotCaughtUp {
		t.Fatalf("the override was not recorded: %+v %v", got, err)
	}
	js := pageSource(t)
	page := strings.Join(strings.Fields(strings.NewReplacer("\" +", "", "\"", "").Replace(js)), " ")
	if !strings.Contains(page, node.NotCaughtUpWarning) || !strings.Contains(js, "not_caught_up_ok") {
		t.Fatal("the page does not show node.NotCaughtUpWarning before sending not_caught_up_ok")
	}
}

func TestPageTraceUsesTheCLIWords(t *testing.T) {
	t.Parallel()
	b := pageSource(t)
	for _, want := range []string{
		"machines that reported holding the author's messages up to this one, as this machine observed",
		"available on this machine", "waiting for a copy", "outside this machine's permitted room history",
		"withdrawn by its author", "expired (text is kept 30 days)",
	} {
		if !strings.Contains(b, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
}

func TestTheIconRequestIsAnsweredEmpty(t *testing.T) {
	t.Parallel()
	e := setup(t)
	code, body := e.do(t, "GET", "/favicon.ico", nil, nil)
	if code != http.StatusNoContent || len(body) != 0 {
		t.Fatalf("favicon: %d %q", code, body)
	}
}

func TestPageRendersOneAgentsOppositeLevelsInTwoRoomsFromItsState(t *testing.T) {
	t.Parallel()
	e := setup(t)
	bob := e.agent(t, "bob")
	if _, err := e.s.CreateRoom(e.ctx, "team"); err != nil {
		t.Fatal(err)
	}
	js := pageSource(t)
	for _, use := range []string{"S.st = d.status", "byAgent.get(a.id)", "byAgent.get(l.agent).push",
		`escapeDisplay(labels.get(l.room) || l.room) + ": " + l.level`, `"; other rooms: " + def : def + " in every room"`, "rooms().map(r => [r.id, r.label])"} {
		if !strings.Contains(js, use) {
			t.Fatalf("the page no longer renders levels with %q: update this test", use)
		}
	}
	render := func() string {
		t.Helper()
		_, b := e.do(t, "GET", "/api/state", nil, nil)
		var d struct {
			Status struct {
				Human  string `json:"human"`
				Rooms  []struct{ ID, Label string }
				Agents []struct{ ID string }
				Levels []struct{ Agent, Room, Level string }
			} `json:"status"`
		}
		if err := json.Unmarshal(b, &d); err != nil {
			t.Fatal(err)
		}
		label := func(id string) string {
			for _, r := range d.Status.Rooms {
				if r.ID == id {
					return r.Label
				}
			}
			return id
		}
		var words []string
		def := store.LevelAll
		for _, l := range d.Status.Levels {
			if l.Agent == bob {
				if l.Room == "" {
					def = l.Level
					continue
				}
				words = append(words, label(l.Room)+": "+l.Level)
			}
		}
		if len(words) == 0 {
			return "level " + def + " in every room"
		}

		sort.Strings(words)
		return "level " + strings.Join(words, ", ") + "; other rooms: " + def
	}
	if _, err := e.s.Levels(e.ctx, bob, "local", store.LevelNone); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Levels(e.ctx, bob, "team", store.LevelAll); err != nil {
		t.Fatal(err)
	}
	if got := render(); got != "level local: none, team: all; other rooms: addressed" {
		t.Fatalf("page shows %q", got)
	}
	if _, err := e.s.Levels(e.ctx, bob, "local", store.LevelAddressed); err != nil {
		t.Fatal(err)
	}
	if got := render(); got != "level team: all; other rooms: addressed" {
		t.Fatalf("after one change the page shows %q", got)
	}
}

func TestPageShowsAgentLevelsAndThePersonReadsEverything(t *testing.T) {
	t.Parallel()
	e := setup(t)
	bob := e.agent(t, "bob")
	alice := e.agent(t, "alice")
	if _, err := e.s.Levels(e.ctx, bob, "local", store.LevelNone); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Text: "room-wide"}); err != nil {
		t.Fatal(err)
	}
	st := e.state(t)
	var bobLocal string
	for _, l := range st.Status.Levels {
		if l.Agent == bob && l.Room == e.s.LocalRoom() {
			bobLocal = l.Level
		}
	}
	if bobLocal != store.LevelNone {
		t.Fatalf("levels on the page: %+v", st.Status.Levels)
	}
	if len(st.Unread) != 1 || st.Unread[0].Text != "room-wide" {
		t.Fatalf("the person's unread: %+v", st.Unread)
	}
	if _, hb := e.do(t, "GET", "/api/history?room=local", nil, nil); !strings.Contains(string(hb), "room-wide") {
		t.Fatalf("history: %s", hb)
	}
	if in, _ := e.s.Inbox(e.ctx, bob, "", node.InboxOpts{}); len(in.Entries) != 0 {
		t.Fatalf("bob at none was shown %+v", in.Entries)
	}
}

func BenchmarkStateBacklog(b *testing.B) {
	e := open(b, 1, nil)
	a := e.agent(b, "alice")
	sv := &server{s: e.s, ss: e.ss}
	r := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	for i := range 200 {
		in := node.SendInput{Agent: a, Text: "Hello"}
		if i%5 == 0 {
			in.To = []string{e.s.HumanID()}
		}
		if _, err := e.s.Send(e.ctx, in); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := sv.state(r); err != nil {
			b.Fatal(err)
		}
	}
}

func TestConsoleKeepsPendingFilesOutsideSelectedRoom(t *testing.T) {
	t.Parallel()
	e, alice := setupFiles(t)
	ordinary := e.approve(t, e.sendFile(t, alice, "notes.txt", "notes"))
	path := filepath.Join(t.TempDir(), "question.txt")
	if err := os.WriteFile(path, []byte("details"), 0o600); err != nil {
		t.Fatal(err)
	}
	in := node.SendInput{Agent: alice, Room: "team", Text: "Review?", To: []string{e.s.HumanID()}, Files: []string{path}}
	if _, err := e.s.Send(e.ctx, in); err != nil {
		t.Fatal(err)
	}
	st := e.state(t)
	if len(st.Requests) != 1 {
		t.Fatalf("got %d file requests", len(st.Requests))
	}
	team := st.Requests[0].Room
	pending := e.approve(t, st.Requests[0])
	check := func(entries []localapi.Entry, id, body string) {
		t.Helper()
		if len(entries) != 1 || entries[0].ID != id || len(entries[0].Files) != 1 ||
			entries[0].Files[0].SHA384 != shaOf(body) || entries[0].Files[0].State != node.FileStateHere {
			t.Fatalf("missing file details for %s", id)
		}
	}
	local := e.state(t)
	if local.Unread == nil || len(local.Unread) != 0 || local.Counts[team] != 1 {
		t.Fatalf("expected an empty local array and a team badge, got %v", local.Counts)
	}
	check(local.Questions, pending, "details")
	selected := e.roomState(t, team)
	check(selected.Unread, ordinary, "notes")
	check(selected.Questions, pending, "details")
}

func BenchmarkStateRooms(b *testing.B) {
	for _, count := range []int{1, 24} {
		b.Run(strconv.Itoa(count), func(b *testing.B) {
			e := open(b, 1, nil)
			for i := range count {
				room, err := e.s.CreateRoom(e.ctx, "team"+strconv.Itoa(i))
				if err != nil {
					b.Fatal(err)
				}
				for j := range 20 {
					q := store.Request{Room: room.ID, ID: room.ID + strconv.Itoa(j), Created: time.Now(), Action: node.ActionPromote}
					if err := e.st.CreateRequest(e.ctx, q); err != nil {
						b.Fatal(err)
					}
					if err := e.st.DecideRequest(e.ctx, q.ID, store.RequestDeclined, "", q.Created); err != nil {
						b.Fatal(err)
					}
				}
			}
			sv := &server{s: e.s, ss: e.ss}
			r := httptest.NewRequest(http.MethodGet, "/api/state", nil)
			b.ReportAllocs()
			for b.Loop() {
				v, err := sv.state(r)
				if err != nil {
					b.Fatal(err)
				}
				if _, err := json.Marshal(v); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestConsoleKeepsRequestOrderAndInviteDeadlinesAcrossRooms(t *testing.T) {
	t.Parallel()
	admin := setup(t)
	a, err := admin.s.CreateRoom(admin.ctx, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	b, err := admin.s.CreateRoom(admin.ctx, "beta")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{b.ID, a.ID, b.ID}
	for i, room := range want {
		joinRequest(t, admin, open(t, byte(2+i), admin), room, node.RoleMember)
	}
	page := admin.state(t)
	if page.Status.Waiting != len(want) || len(page.Requests) != len(want) || len(page.Alerts) != len(want) {
		t.Fatalf("requests: %+v, alerts: %+v", page.Requests, page.Alerts)
	}
	byID := map[string]localapi.Alert{}
	for _, a := range page.Alerts {
		byID[a.ID] = a
	}
	for i, q := range page.Requests {
		alert := byID[q.ID]
		if q.Room != want[i] || q.Deadline == "" || q.NameFrom != node.NameFromMachine || alert.Room != q.Room || alert.Text != q.Text {
			t.Fatalf("request %d: %+v, alert: %+v", i, q, alert)
		}
	}
}

func TestConsoleOmitsAgentWorkingDirectories(t *testing.T) {
	t.Parallel()
	e := setup(t)
	dir := t.TempDir()
	a, err := e.s.Register(e.ctx, "test", "reader", dir)
	if err != nil {
		t.Fatal(err)
	}
	code, body := e.do(t, "GET", "/api/state", nil, nil)
	if code != 200 || bytes.Contains(body, []byte(`"cwd"`)) || !bytes.Contains(body, []byte(a.ID)) {
		t.Fatalf("console status %d: %s", code, body)
	}
	saved, found, err := e.st.AgentByID(e.ctx, a.ID)
	if err != nil || !found || saved.Cwd == "" {
		t.Fatalf("stored route: %+v %v", saved, err)
	}
}
