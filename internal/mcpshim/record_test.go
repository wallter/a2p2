package mcpshim

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
)

// recorder is a local API socket in front of a real daemon: it records
// every call the shim makes, with its body, and passes it on.
type recorder struct {
	mu    sync.Mutex
	calls []string
	notes []string // status calls that asked to use up a person's notice
}

func record(t *testing.T, real string) (*localapi.Client, *recorder) {
	t.Helper()
	dir, err := os.MkdirTemp(sockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "rec")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	up := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", real)
	}}}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		name := strings.TrimPrefix(r.URL.Path, "/v2/")
		rec.mu.Lock()
		rec.calls = append(rec.calls, name)
		if name == "status" && bytes.Contains(body, []byte("show_notice")) {
			rec.notes = append(rec.notes, string(body))
		}
		rec.mu.Unlock()
		req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, "http://a2p2"+r.URL.Path, bytes.NewReader(body))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		req.Header.Set("Content-Type", r.Header.Get("Content-Type"))
		// The local key (Windows): passed on as the shim sent it.
		if k := r.Header.Get(localapi.KeyHeader); k != "" {
			req.Header.Set(localapi.KeyHeader, k)
		}
		res, err := up.Do(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer res.Body.Close()
		w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
		w.WriteHeader(res.StatusCode)
		io.Copy(w, res.Body)
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	// The real daemon's key, where it wrote one (Windows), read at each
	// call as daemon.Client does.
	key := func() string {
		k, _ := os.ReadFile(filepath.Join(filepath.Dir(real), "local.key"))
		return strings.TrimSpace(string(k))
	}
	return localapi.NewClient(sock).WithKey(key), rec
}

// P3: driving every tool, with good and bad arguments, makes only the
// calls an agent may make; none reaches confirm, requests, a room change,
// net, alerts or stop, and no status call uses up a person's notice.
func TestEveryToolMakesOnlyAgentCalls(t *testing.T) {
	_, home := startDaemonHome(t)
	c, rec := record(t, daemon.SockPath(home))
	a := connect(t, c, "alice")
	b := connect(t, c, "bob")
	bob := agentID(t, b)
	out := ok(t, a, "send", map[string]any{"text": "hi", "to": []string{bob}})
	id := idOf(t, out)
	file := filepath.Join(t.TempDir(), "a.log")
	if err := os.WriteFile(file, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	sha := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" // of "abc"
	for _, step := range []struct {
		cs   string
		tool string
		args map[string]any
	}{
		{"b", "inbox", map[string]any{}},
		{"b", "inbox", map[string]any{"thread": id}},
		{"b", "inbox", map[string]any{"recent": 5}},
		{"b", "inbox", map[string]any{"recent": 5, "max_bytes": 1000}},
		{"b", "inbox", map[string]any{"thread": id, "max_bytes": 1000}},
		{"b", "inbox", map[string]any{"level": "none", "peek": true}},
		{"b", "inbox", map[string]any{"skipped": true}},
		{"b", "inbox", map[string]any{"skipped": true, "max_bytes": 1000}},
		{"b", "inbox", map[string]any{"peek": true, "max_bytes": 1000}},
		{"b", "inbox", map[string]any{"level": "all"}},
		{"b", "reply", map[string]any{"id": id, "text": "ok"}},
		{"b", "ack", map[string]any{"id": id}},
		{"a", "ask_human", map[string]any{"question": "Ship?", "choices": []string{"yes", "no"}}},
		{"a", "ask_human", map[string]any{"question": "Choose a branch"}},
		{"a", "send", map[string]any{"text": "v2", "replaces": id}},
		{"a", "send", map[string]any{"text": "", "replaces": id}},
		{"a", "send", map[string]any{"text": "x", "room": "nope"}},
		{"a", "send", map[string]any{"text": "x", "reply_to": "nope", "ask_handled": true}},
		{"a", "ack", map[string]any{"id": "nope"}},
		{"a", "reply", map[string]any{"id": "nope", "text": "x"}},
		{"a", "inbox", map[string]any{"room": "nope", "wait_seconds": 1, "limit": 3}},
		{"a", "whoami", map[string]any{}},
		{"a", "peers", map[string]any{}},
		// files: a send with files goes out or waits; fetch never
		// confirms, and nothing reaches the room's files setting
		{"a", "send", map[string]any{"text": "the log", "files": []string{file}}},
		{"a", "send", map[string]any{"text": "v3", "replaces": id, "files": []string{"sha384:" + sha}}},
		{"a", "send", map[string]any{"text": "x", "files": []string{"relative"}}},
		{"b", "inbox", map[string]any{"fetch": sha}},
		{"b", "inbox", map[string]any{"fetch": sha, "room": "local", "wait_seconds": 1}},
		{"b", "inbox", map[string]any{"fetch": "nothex"}},
		{"a", "inbox", map[string]any{}},
	} {
		cs := a
		if step.cs == "b" {
			cs = b
		}
		call(t, cs, step.tool, step.args)
	}
	allowed := []string{"identity", "register", "send", "inbox", "seen", "thread", "history", "view_page", "ack", "status", "level", "unread", "fetch"}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.calls) < 15 || !slices.Contains(rec.calls, "view_page") {
		t.Fatalf("recorded only %v", rec.calls)
	}
	for _, name := range rec.calls {
		if !slices.Contains(allowed, name) {
			t.Errorf("a tool made the local call %q", name)
		}
	}
	if len(rec.notes) != 0 {
		t.Errorf("a tool used up a person's notice: %v", rec.notes)
	}
}

// After registration, identity costs one call. The first inbox can
// reuse the immutable machine and local room IDs from that response.
func TestWhoamiAndInboxSkipMachineStatus(t *testing.T) {
	_, home := startDaemonHome(t)
	c, rec := record(t, daemon.SockPath(home))
	a := connectStarted(t, c, "reader", "")
	ok(t, a, "whoami", nil)
	ok(t, a, "whoami", nil)
	ok(t, a, "inbox", nil)
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if !slices.Equal(rec.calls, []string{"register", "identity", "identity", "inbox"}) {
		t.Fatalf("local calls: %v", rec.calls)
	}
}

// Registration IDs stay short even if a later identity lookup needs
// the whole machine key. The session must follow the current display.
func TestWhoamiTracksTheDisplayedMailboxID(t *testing.T) {
	_, home := startDaemonHome(t)
	var shared, legacy atomic.Bool
	pc := proxy(t, daemon.SockPath(home), func(_ string, b []byte) []byte { return b },
		func(path string, status int, b []byte) (int, []byte) {
			if legacy.Load() {
				switch path {
				case "/v2/identity":
					return 404, []byte(`{"code":"invalid_request","error":"unknown route"}`)
				case "/v2/status":
					var st localapi.Status
					if err := json.Unmarshal(b, &st); err != nil {
						t.Error(err)
					}
					st.IDShared = true
					for i := range st.Agents {
						st.Agents[i].Listening = true
					}
					b, _ = json.Marshal(st)
				}
			}
			if path == "/v2/identity" && shared.Load() {
				var v localapi.IdentityResp
				if err := json.Unmarshal(b, &v); err != nil {
					t.Error(err)
				}
				v.IDShared = true
				v.Agent = "reader@" + v.Node
				b, _ = json.Marshal(v)
			}
			return status, b
		})
	reader := connectAs(t, pc, "codex", "reader")
	shortID := agentID(t, reader)
	shared.Store(true)
	var v struct{ Agent, Machine, Wake string }
	raw := ok(t, reader, "whoami", nil)
	if err := json.Unmarshal([]byte(raw), &v); err != nil || !core.ValidNode(v.Machine) ||
		v.Agent != "reader@"+v.Machine || !strings.HasPrefix(v.Agent, shortID) || strings.Contains(v.Wake, "--as reader@") {
		t.Fatalf("shared prefix: %s", raw)
	}
	legacy.Store(true)
	raw = ok(t, reader, "whoami", nil)
	if !strings.Contains(raw, `"agent":"`+v.Agent+`"`) || !strings.Contains(raw, `"listening":true`) {
		t.Fatalf("older daemon: %s", raw)
	}
	legacy.Store(false)
	shared.Store(false)
	if got := agentID(t, reader); got != shortID {
		t.Fatalf("after collision cleared: got %q, want %q", got, shortID)
	}
}

func TestWhoamiFallsBackOnlyForAnUnknownIdentityRoute(t *testing.T) {
	c, home := startDaemonHome(t)
	for range 2 {
		if err := c.Call(t.Context(), "room/create", localapi.RoomReq{Room: "team"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	reader := connectAs(t, c, "codex", "reader")
	writer := connect(t, c, "writer")
	id := agentID(t, reader)
	ok(t, reader, "inbox", map[string]any{"level": "addressed", "peek": true})
	ok(t, writer, "send", map[string]any{"text": "direct", "to": []string{id}})
	want := ok(t, reader, "whoami", nil)
	if !strings.Contains(want, `"different_versions"`) {
		t.Fatalf("expected different MCP and daemon builds before testing fallback: %s", want)
	}
	if strings.Count(want, "team#") != 2 || !strings.Contains(want, `"unread":1`) || !strings.Contains(want, `"level":"addressed"`) {
		t.Fatal(want)
	}
	for _, status := range []int{404, 400, 500} {
		pc := proxy(t, daemon.SockPath(home), func(path string, body []byte) []byte { return body }, func(path string, code int, body []byte) (int, []byte) {
			if path == "/v2/identity" {
				return status, []byte(`{"error":"identity refused","code":"invalid_request"}`)
			}
			return code, body
		})
		got, isErr := call(t, connectAs(t, pc, "codex", "reader"), "whoami", nil)
		if status == 404 {
			if isErr || got != want {
				t.Fatalf("old daemon: %s, want %s", got, want)
			}
		} else if !isErr || !strings.Contains(got, "identity refused") {
			t.Fatalf("status %d: %s", status, got)
		}
	}
}

// D132. A cold poll does not need a machine lookup until it labels a room.
func TestQuietInboxSkipsStatusAndKeepsConfirmation(t *testing.T) {
	direct, home := startDaemonHome(t)
	c, rec := record(t, daemon.SockPath(home))
	reader := connect(t, c, "reader")
	first := ok(t, reader, "inbox", nil)
	const quietPeek = `{"marked_seen":false,"unread":0,"rooms":[],"first_lines":[]}`
	for _, args := range []map[string]any{{"peek": true}, {"peek": true, "max_bytes": 512, "room": "local"}} {
		if got := ok(t, reader, "inbox", args); got != quietPeek {
			t.Errorf("quiet peek %v: %d bytes %s", args, len(got), got)
		}
	}
	rec.mu.Lock()
	calls := slices.Clone(rec.calls)
	rec.mu.Unlock()
	if first != `{"messages":[]}` || !slices.Equal(calls, []string{"register", "inbox", "unread", "unread"}) {
		t.Errorf("cold poll: %d bytes %s calls %v", len(first), first, calls)
	}
	for _, args := range []map[string]any{{"recent": 2}, {"recent": 2, "max_bytes": 512}, {"first": []string{"READY"}}} {
		if s := ok(t, reader, "inbox", args); s != `{"messages":[]}` {
			t.Errorf("quiet %v: %s", args, s)
		}
	}
	rec.mu.Lock()
	calls = slices.Clone(rec.calls)
	rec.mu.Unlock()
	if slices.Contains(calls, "status") {
		t.Errorf("empty views queried status: %v", calls)
	}
	writer := newWriter(t, direct, "writer")
	writer.send(localapi.SendReq{Text: "READY for review"})
	page, raw := readHeld(t, reader, "")
	if len(page.Messages) != 1 || page.Seen == "" || !strings.Contains(raw, notice) || !strings.Contains(raw, `"local":true`) {
		t.Fatalf("mail lost notice, token or room: %s", raw)
	}
	for _, args := range []map[string]any{{"recent": 2}, {"recent": 2, "max_bytes": 512}, {"peek": true}} {
		if s := ok(t, reader, "inbox", args); !strings.Contains(s, notice) || !strings.Contains(s, "READY for review") {
			t.Errorf("missing message or notice for %v: %s", args, s)
		}
	}
	_, ack := readHeld(t, reader, page.Seen)
	if ack != `{"confirmed":1,"messages":[]}` {
		t.Errorf("confirmation: %d bytes %s", len(ack), ack)
	}
	if s := ok(t, reader, "inbox", map[string]any{"wait_seconds": 1}); s != `{"messages":[],"waited":true}` {
		t.Errorf("timeout: %s", s)
	}
	if s := ok(t, reader, "inbox", map[string]any{"level": "addressed"}); !strings.Contains(s, notice) || !strings.Contains(s, `"levels":`) {
		t.Errorf("level labels need notice: %s", s)
	}
	if s := ok(t, reader, "inbox", map[string]any{"peek": true, "level": "all"}); !strings.Contains(s, notice) || !strings.Contains(s, `"local":true`) {
		t.Errorf("peek with level needs room and notice: %s", s)
	}
	writer.send(localapi.SendReq{Text: "second review"})
	next, _ := readHeld(t, reader, "")
	got := ok(t, reader, "inbox", map[string]any{"peek": true, "seen": next.Seen})
	if got != `{"confirmed":1,`+quietPeek[1:] {
		t.Errorf("peek confirmation: %s", got)
	}
}

func TestImmediateConfirmationReturnsNextPageInOneCall(t *testing.T) {
	direct, home := startDaemonHome(t)
	c, rec := record(t, daemon.SockPath(home))
	reader := connect(t, c, "reader")
	agentID(t, reader)
	writer := newWriter(t, direct, "writer")
	for _, s := range []string{"READY one", "later", "READY two"} {
		writer.send(localapi.SendReq{Text: s})
	}
	first, _ := readPage(t, reader, map[string]any{"limit": 1, "max_bytes": 512})
	if len(first.Messages) != 1 || first.Messages[0].Text != "READY one" || first.More != 2 || first.Seen == "" {
		t.Fatal(first)
	}
	second, raw := readPage(t, reader, map[string]any{"seen": first.Seen, "first": []string{"READY"}, "max_bytes": 512})
	if len(second.Messages) != 1 || second.Messages[0].Text != "READY two" || len(raw) > 512 || second.Seen == "" || !strings.Contains(raw, `"confirmed":1`) {
		t.Fatal(raw)
	}
	third, raw := readPage(t, reader, map[string]any{"seen": second.Seen})
	if len(third.Messages) != 1 || third.Messages[0].Text != "later" || third.Seen == "" {
		t.Fatal(raw)
	}
	last, raw := readHeld(t, reader, third.Seen)
	if last.Confirmed != 1 || len(last.Messages) != 0 {
		t.Fatal(raw)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if !slices.Equal(rec.calls, []string{"register", "identity", "inbox", "seen", "seen", "seen"}) {
		t.Fatalf("daemon calls %v", rec.calls)
	}
}

func TestNextPageFallbackAndRetry(t *testing.T) {
	for _, mode := range []string{"legacy", "lost reply"} {
		t.Run(mode, func(t *testing.T) {
			direct, home := startDaemonHome(t)
			var dropped atomic.Bool
			c := proxy(t, daemon.SockPath(home), func(path string, b []byte) []byte {
				if path == "/v2/seen" && mode == "legacy" {
					return strip(b, "next")
				}
				return b
			}, func(path string, status int, b []byte) (int, []byte) {
				if path == "/v2/seen" && mode == "lost reply" && status == http.StatusOK && !dropped.Swap(true) {
					return http.StatusInternalServerError, []byte(`{"error":"injected"}`)
				}
				return status, b
			})
			reader := connect(t, c, "reader")
			agentID(t, reader)
			writer := newWriter(t, direct, "writer")
			for _, msg := range []string{"one", "later", "READY two"} {
				writer.send(localapi.SendReq{Text: msg})
			}
			first, _ := readPage(t, reader, map[string]any{"limit": 1})
			second, raw := readPage(t, reader, map[string]any{"seen": first.Seen, "first": []string{"READY"}})
			if len(second.Messages) != 1 || second.Messages[0].Text != "READY two" || second.Seen == "" {
				t.Fatal(raw)
			}
			if mode == "legacy" && !strings.Contains(raw, `"confirmed":1`) {
				t.Fatal(raw)
			}
			if mode == "lost reply" && strings.Contains(raw, `"confirmed":`) {
				t.Fatalf("retry counted an already confirmed page: %s", raw)
			}
			if mode == "lost reply" && !dropped.Load() {
				t.Fatal("did not drop a reply")
			}
			// Only the first page was confirmed, including after a retry.
			again, raw := readPage(t, reader, map[string]any{"seen": ""})
			if len(again.Messages) != 2 || again.Messages[0].Text != "later" || again.Messages[1].Text != "READY two" {
				t.Fatal(raw)
			}
		})
	}
}

// A harness can keep the same MCP process across daemon upgrades.
// Requirements: A1
func TestWhoamiReportsOnlyKnownVersionDifferences(t *testing.T) {
	real, home := startDaemonHome(t)
	unknown := newShim(real, "test", "unknown", "/work/unknown")
	if body, err := unknown.whoami(t.Context(), whoamiIn{}); err != nil || strings.Contains(body, `"different_versions"`) {
		t.Fatalf("MCP build unavailable: %s, %v", body, err)
	}
	var calls atomic.Int32
	c := proxy(t, daemon.SockPath(home), func(_ string, body []byte) []byte { return body },
		func(path string, status int, body []byte) (int, []byte) {
			if path != "/v2/identity" {
				return status, body
			}
			var snapshot localapi.IdentityResp
			if err := json.Unmarshal(body, &snapshot); err != nil || snapshot.Version != "test" {
				t.Errorf("daemon identity version %q: %v", snapshot.Version, err)
				return status, body
			}
			switch calls.Add(1) {
			case 1:
				snapshot.Version = "" // prior identity route
			case 2, 4:
				snapshot.Version = "v0" // same as the MCP process
			default:
				return status, body
			}
			out, err := json.Marshal(snapshot)
			if err != nil {
				t.Error(err)
			}
			return status, out
		})
	a := connect(t, c, "reader")
	for i, mismatch := range []bool{false, false, true, false} {
		body := ok(t, a, "whoami", nil)
		var who struct {
			Versions map[string]string `json:"different_versions"`
		}
		if err := json.Unmarshal([]byte(body), &who); err != nil {
			t.Fatal(err)
		}
		if mismatch {
			if who.Versions["mcp"] != "v0" || who.Versions["daemon"] != "test" {
				t.Fatalf("missing build labels: %s", body)
			}
		} else if strings.Contains(body, `"different_versions"`) {
			t.Fatalf("unnecessary field on call %d: %s", i+1, body)
		}
	}
}

func TestWorkerRegistersOnceBeforeReading(t *testing.T) {
	_, home := startDaemonHome(t)
	c, rec := record(t, daemon.SockPath(home))
	w := connectStarted(t, c, "worker", "lead")
	refusal(t, w, "inbox", map[string]any{"max_bytes": 511})
	rec.mu.Lock()
	before := slices.Clone(rec.calls)
	rec.mu.Unlock()
	if !slices.Equal(before, []string{"status", "register"}) {
		t.Fatalf("invalid budget changed worker level: %v", before)
	}
	ok(t, w, "inbox", nil)
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if !slices.Equal(rec.calls, []string{"status", "register", "level", "inbox"}) {
		t.Fatalf("worker startup: %v", rec.calls)
	}
}

func TestStartupRegistrationRecovery(t *testing.T) {
	_, home := startDaemonHome(t)
	for _, route := range []string{"register", "identity"} {
		t.Run(route, func(t *testing.T) {
			var registrations, identities atomic.Int32
			c := proxy(t, daemon.SockPath(home), func(_ string, body []byte) []byte { return body },
				func(path string, status int, body []byte) (int, []byte) {
					switch path {
					case "/v2/register":
						if registrations.Add(1) == 1 && route == "register" {
							return 500, []byte(`{"error":"temporarily unavailable","code":"unavailable"}`)
						}
					case "/v2/identity":
						if identities.Add(1) == 1 && route == "identity" {
							return 400, []byte(`{"error":"forgotten","code":"not_registered"}`)
						}
					}
					return status, body
				})
			a := connectStarted(t, c, "reader", "")
			if registrations.Load() != 1 {
				t.Fatal("expected registration before first tool call")
			}
			ok(t, a, "whoami", nil)
			ok(t, a, "whoami", nil)
			if registrations.Load() != 2 {
				t.Fatalf("got %d registrations, want one startup and one retry", registrations.Load())
			}
		})
	}
}

func TestWorkerReusesOnlyCompleteReadinessIDs(t *testing.T) {
	direct, home := startDaemonHome(t)
	ready, err := direct.BriefStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Run("wrong machine", func(t *testing.T) {
		c, rec := record(t, daemon.SockPath(home))
		sh := newShim(c, "test", "worker", "/work")
		if _, err := sh.start(t.Context(), ready, "lead@elsewhere", "v0"); err == nil {
			t.Fatal("accepted a lead on another machine")
		}
		rec.mu.Lock()
		defer rec.mu.Unlock()
		if len(rec.calls) != 0 {
			t.Fatalf("unexpected calls before refusal: %v", rec.calls)
		}
	})
	for _, tc := range []struct {
		name   string
		status localapi.BriefStatus
		want   []string
	}{
		{"complete", ready, []string{"register"}},
		{"missing node", localapi.BriefStatus{Local: ready.Local}, []string{"status", "register"}},
		{"missing room", localapi.BriefStatus{Node: ready.Node}, []string{"status", "register"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, rec := record(t, daemon.SockPath(home))
			sh := newShim(c, "test", "worker", "/work")
			lead := "lead@" + core.ShortNode(ready.Node)
			if _, err := sh.start(t.Context(), tc.status, lead, "v0"); err != nil {
				t.Fatal(err)
			}
			rec.mu.Lock()
			defer rec.mu.Unlock()
			if !slices.Equal(rec.calls, tc.want) {
				t.Fatalf("startup calls %v, want %v", rec.calls, tc.want)
			}
		})
	}
}

func TestOversizedNextPageKeepsPreviousConfirmation(t *testing.T) {
	c := startDaemon(t)
	reader := connect(t, c, "reader")
	agentID(t, reader)
	writer := newWriter(t, c, "writer")
	writer.send(localapi.SendReq{Text: "first"})
	writer.send(localapi.SendReq{Text: "second"})
	first, _ := readHeld(t, reader, "")
	if len(first.Messages) != 2 || first.Seen == "" {
		t.Fatal(first)
	}
	large := writer.send(localapi.SendReq{Text: strings.Repeat("x", 2000)})
	tail := writer.send(localapi.SendReq{Text: "last"})
	args := map[string]any{"seen": first.Seen, "max_bytes": 512}
	ref := refusal(t, reader, "inbox", args)
	if ref.Code != "too_large" || !strings.Contains(ref.Error, "2 confirmed from the previous page") ||
		!strings.Contains(ref.Error, "this page stays unread") || !strings.Contains(ref.Error, "max_bytes") {
		t.Fatalf("ambiguous refusal: %+v", ref)
	}
	if n := unread(t, reader); n != 2 {
		t.Fatalf("after refusal: %d unread, want 2", n)
	}
	// Replaying the same receipt cannot confirm the two unseen messages.
	ref = refusal(t, reader, "inbox", args)
	if ref.Code != "too_large" || strings.Contains(ref.Error, "confirmed from the previous page") {
		t.Fatalf("repeated confirmation: %+v", ref)
	}
	next, _ := readHeld(t, reader, first.Seen)
	if next.Confirmed != 0 || next.Seen == "" || !slices.Equal(ids(next), []string{large, tail}) {
		t.Fatal("retry skipped mail or counted an old confirmation")
	}
	last, _ := readHeld(t, reader, next.Seen)
	if last.Confirmed != 2 || len(last.Messages) != 0 {
		t.Fatal(last)
	}
}

// A valid token commits even if a later room lookup fails. Check the
// combined call, a separate unread call and a non-unread view.
func TestInboxReportsConfirmationBeforeARefusedRead(t *testing.T) {
	c := startDaemon(t)
	reader := connect(t, c, "reader")
	agentID(t, reader)
	writer := newWriter(t, c, "writer")
	for _, args := range []map[string]any{
		{"room": "missing"},
		{"room": "missing", "wait_seconds": 1},
		{"room": "missing", "recent": 1},
	} {
		writer.send(localapi.SendReq{Text: "reviewed"})
		p, _ := readHeld(t, reader, "")
		if len(p.Messages) != 1 || p.Seen == "" {
			t.Fatal(p)
		}
		writer.send(localapi.SendReq{Text: "still unread"})
		args["seen"] = p.Seen
		first := refusal(t, reader, "inbox", args)
		again := refusal(t, reader, "inbox", args)
		const prefix = "1 confirmed from the previous page. "
		if first.Error != prefix+again.Error || first.Code != again.Code || first.Retryable != again.Retryable || !strings.Contains(again.Error, "missing") {
			t.Errorf("args %v: first %+v, replay %+v", args, first, again)
		}
		next, _ := readHeld(t, reader, "")
		if len(next.Messages) != 1 || next.Messages[0].Text != "still unread" {
			t.Fatal(next)
		}
		readHeld(t, reader, next.Seen)
	}
}

// A malformed selector is an argument error, before any receipt, level
// change or lookup. A well-formed ID that is absent still needs the daemon.
func TestMalformedInboxSelectorsPreservePageAndLevel(t *testing.T) {
	direct, home := startDaemonHome(t)
	c, rec := record(t, daemon.SockPath(home))
	reader := connect(t, c, "reader")
	agentID(t, reader)
	writer := newWriter(t, direct, "writer")
	id := writer.send(localapi.SendReq{Text: "review this"})
	page, _ := readHeld(t, reader, "")
	if page.Seen == "" {
		t.Fatal("missing receipt")
	}
	rec.mu.Lock()
	rec.calls = nil
	rec.mu.Unlock()
	for _, tc := range []struct {
		args map[string]any
		hint string
	}{
		{map[string]any{"room": "", "level": "none"}, "room"},
		{map[string]any{"room": "  ", "level": "none"}, "room"},
		{map[string]any{"thread": ""}, "thread"},
		{map[string]any{"fetch": ""}, "fetch"},
		{map[string]any{"level": ""}, "level"},
		{map[string]any{"thread": id, "after": ""}, "after"},
		{map[string]any{"recent": 1, "before": ""}, "before"},
		{map[string]any{"fetch": id}, "message id"},
		{map[string]any{"fetch": strings.Repeat("a", 95)}, "96 lowercase hex"},
		{map[string]any{"thread": "abc", "level": "none"}, "too short"},
		{map[string]any{"thread": id, "after": "A12"}, "too short"},
		{map[string]any{"recent": 1, "before": "x:123"}, "too short"},
		{map[string]any{"skipped": true, "before": "v:abc"}, "too short"},
	} {
		tc.args["seen"] = page.Seen
		r := refusal(t, reader, "inbox", tc.args)
		if r.Code != "invalid_request" || r.Retryable || !strings.Contains(r.Error, tc.hint) || strings.Contains(r.Error, "confirmed") {
			t.Errorf("%v: %+v", tc.args, r)
		}
	}
	rec.mu.Lock()
	if len(rec.calls) != 0 {
		t.Errorf("invalid input reached daemon: %v", rec.calls)
	}
	rec.mu.Unlock()
	rooms := parseLevels(t, ok(t, reader, "whoami", nil)).Rooms
	if len(rooms) != 1 || rooms[0].Level != "all" || rooms[0].Unread != 1 {
		t.Errorf("mailbox changed: %+v", rooms)
	}
	if next, _ := readHeld(t, reader, page.Seen); next.Confirmed != 1 {
		t.Fatal("invalid selector consumed the receipt")
	}
}

// Requirements: D9
func TestBlankDestinationsCannotPostOrReply(t *testing.T) {
	_, home := startDaemonHome(t)
	c, rec := record(t, daemon.SockPath(home))
	a := connect(t, c, "alice")
	agentID(t, a)
	w := connectStarted(t, c, "worker", "alice")
	rec.mu.Lock()
	rec.calls = nil
	rec.mu.Unlock()
	// The SDK rejects non-string selectors and non-array files before
	// the handler, so these failures do not have our refusal envelope.
	for field, value := range map[string]any{"room": nil, "reply_to": nil, "replaces": nil, "files": "path"} {
		if _, bad := call(t, a, "send", map[string]any{"text": "hello", field: value}); !bad {
			t.Errorf("accepted invalid %s", field)
		}
	}
	for _, tc := range []struct {
		tool  string
		args  map[string]any
		field string
	}{
		{"send", map[string]any{"room": "", "text": "hello"}, "room"},
		{"send", map[string]any{"reply_to": "", "text": "hello"}, "reply_to"},
		{"send", map[string]any{"replaces": " ", "text": "hello"}, "replaces"},
		{"send", map[string]any{"to": []string{}, "text": "hello"}, "to"},
		{"send", map[string]any{"to": nil, "text": "hello"}, "to"},
		{"send", map[string]any{"files": nil, "text": "hello"}, "files"},
		{"send", map[string]any{"files": []string{" "}, "text": "hello"}, "files"},
		{"send", map[string]any{"files": []string{}, "text": "hello"}, "files"},
		{"send", map[string]any{"to": []string{"alice", " "}, "text": "hello"}, "to"},
		{"reply", map[string]any{"id": "123456789abc", "to": nil, "text": "hello"}, "to"},
		{"reply", map[string]any{"id": "123456789abc", "to": []string{""}, "text": "hello"}, "to"},
		{"reply", map[string]any{"id": "123456789abc", "to": []string{}, "text": "hello"}, "to"},
		{"ask_human", map[string]any{"room": "", "question": "ready?"}, "room"},
	} {
		r := refusal(t, a, tc.tool, tc.args)
		if r.Code != "invalid_request" || r.Retryable || !strings.Contains(r.Error, tc.field) {
			t.Errorf("%s %v: %+v", tc.tool, tc.args, r)
		}
	}
	if r := refusal(t, w, "send", map[string]any{"reply_to": "", "text": "hello"}); r.Code != "invalid_request" {
		t.Error(r)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.calls) != 0 {
		t.Errorf("invalid input reached daemon: %v", rec.calls)
	}
}
