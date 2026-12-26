//go:build unix

package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/prompts"
)

// fakeOpenCode is a service with one session, ses_1, of a sub-agent of ses_0.
type fakeOpenCode struct {
	t       *testing.T
	events  chan string
	mu      sync.Mutex
	asks    map[string]string // the requests that wait, by ID
	replies []string
	session string // instead of what ses_1 is; "-" is none
}

const openCodeShell = `"action":"shell","resources":["a","b"],"save":["a *"],"source":{"type":"tool","messageID":"msg_1","id":"call_1"}`

func (f *fakeOpenCode) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if user, pw, _ := r.BasicAuth(); user != "opencode" || pw != "pw" {
		f.t.Errorf("%s by %q", r.URL, user)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	id, reply := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/api/session/ses_1/permission/"), "/reply")
	switch {
	case r.URL.Path == "/api/event":
		f.mu.Unlock()
		defer f.mu.Lock()
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"e\",\"type\":\"server.connected\",\"data\":{\"stream\":\"s\"}}\n\n: heartbeat\n\n")
		for {
			w.(http.Flusher).Flush()
			select {
			case e, more := <-f.events:
				if !more {
					return
				}
				fmt.Fprintf(w, "data: %s\n\n", e)
			case <-r.Context().Done():
				return
			}
		}
	case reply && r.Method == http.MethodPost:
		b, _ := io.ReadAll(r.Body)
		f.replies = append(f.replies, id+" "+string(b))
		if f.asks[id] == "" {
			http.Error(w, `{"_tag":"PermissionNotFoundError"}`, http.StatusNotFound)
			return
		}
		delete(f.asks, id)
		w.WriteHeader(http.StatusNoContent)
	case r.Method != http.MethodGet:
		f.t.Errorf("%s %s", r.Method, r.URL)
	case r.URL.Path == "/api/session/active":
		fmt.Fprint(w, `{"data":{"ses_1":{"type":"running"}}}`)
	case r.URL.Path == "/api/session/ses_1" && f.session == "-":
		http.NotFound(w, r)
	case r.URL.Path == "/api/session/ses_1" && f.session != "":
		fmt.Fprint(w, f.session)
	case r.URL.Path == "/api/session/ses_1":
		fmt.Fprint(w, `{"data":{"id":"ses_1","parentID":"ses_0","title":"T","location":{"directory":"/w"}}}`)
	case r.URL.Path == "/api/session/ses_1/message/msg_1":
		fmt.Fprint(w, `{"data":{"id":"msg_1","type":"assistant","content":[{"type":"text","text":"x"},{"type":"tool","id":"call_1","name":"shell",`+
			`"state":{"status":"running","input":{"command":"a && b","workdir":"sub","description":"d"},"metadata":{}},"time":{"created":1,"ran":1798161568776}}]}}`)
	case r.URL.Path == "/api/session/ses_1/permission":
		var all []string
		for id, ask := range f.asks {
			all = append(all, fmt.Sprintf(`{"id":%q,"sessionID":"ses_1",%s}`, id, ask))
		}
		fmt.Fprintf(w, `{"data":[%s]}`, strings.Join(all, ","))
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeOpenCode) change(id, ask, event string) {
	f.mu.Lock()
	if f.asks[id] = ask; ask == "" {
		delete(f.asks, id)
	}
	f.mu.Unlock()
	f.events <- fmt.Sprintf(`{"id":"e","type":%q,"data":{"sessionID":"ses_1"}}`, event)
}

func watchOpenCode(t *testing.T, asks map[string]string) (*fakeOpenCode, *opencodePrompts, chan []prompts.Prompt) {
	f := &fakeOpenCode{t: t, asks: asks, events: make(chan string, 10)}
	s := &opencodePrompts{opencode: opencodeServer(t, f.ServeHTTP)}
	lists, _ := watching(t, s)
	return f, s, lists
}

func TestOpenCodePromptIsShownWholeAndAnswered(t *testing.T) {
	t.Parallel()
	f, s, lists := watchOpenCode(t, map[string]string{"per_1": openCodeShell}) // it waited before we came
	p := until(t, lists, 1)[0]
	want := prompts.Prompt{ID: "per_1", Session: "ses_0", Name: "T", Folder: "/w/sub", Tool: "shell", Text: "a && b", Whole: true, Since: time.UnixMilli(1798161568776).UTC()}
	if p != want {
		t.Errorf("%+v", p)
	}
	if as, err := s.Answer(t.Context(), "per_1", prompts.Once); as != prompts.Done || err != nil {
		t.Errorf("%q %v", as, err)
	}
	f.change("per_2", openCodeShell, "permission.asked")
	if p := until(t, lists, 1)[0]; p.ID != "per_2" {
		t.Errorf("%+v", p)
	}
	if as, err := s.Answer(t.Context(), "per_2", prompts.Deny); as != prompts.Done || err != nil {
		t.Errorf("%q %v", as, err)
	}
	if as, _ := s.Answer(t.Context(), "per_2", prompts.Once); as != prompts.Already {
		t.Errorf("a second answer: %q", as)
	}
	if want := []string{`per_1 {"decision":"once"}`, `per_2 {"decision":"reject"}`}; !slices.Equal(f.replies, want) {
		t.Errorf("%q", f.replies)
	}
}

// The command names the folder sub, and nobody knows of what.
func TestOpenCodeCommandInAnUnknownFolderIsOnlyDenied(t *testing.T) {
	t.Parallel()
	for what, session := range map[string]string{"no session": "-", "no folder": `{"data":{"title":"T"}}`,
		"a relative one": `{"data":{"location":{"directory":"w"}}}`, "no JSON": `<html>`} {
		f := &fakeOpenCode{t: t, asks: map[string]string{"per_1": openCodeShell}, events: make(chan string, 10), session: session}
		b := prompts.NewBoard(func() bool { return true }, &opencodePrompts{opencode: opencodeServer(t, f.ServeHTTP)})
		ctx, stop := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); b.Run(ctx) }()
		var cs []prompts.Card
		for deadline := time.Now().Add(5 * time.Second); len(cs) == 0 && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			cs, _ = b.Open()
		}
		if len(cs) != 1 || cs[0].Whole || cs[0].Text != "a && b" {
			t.Errorf("%s: %+v", what, cs)
		}
		stop()
		<-done
	}
}

func TestOpenCodeFirstAnswerCounts(t *testing.T) {
	t.Parallel()
	f, s, lists := watchOpenCode(t, map[string]string{"per_1": openCodeShell, "per_2": openCodeShell})
	until(t, lists, 2)
	// Both at once: the terminal was first and the news is not here yet.
	f.mu.Lock()
	delete(f.asks, "per_1")
	f.mu.Unlock()
	if as, err := s.Answer(t.Context(), "per_1", prompts.Once); as != prompts.Already || err != nil {
		t.Errorf("%q %v", as, err)
	}
	// One that ends with the turn, of which OpenCode says nothing by itself.
	f.change("per_2", "", "session.execution.interrupted")
	until(t, lists, 0)
	if as, err := s.Answer(t.Context(), "per_2", prompts.Once); as != prompts.Already || err != nil || len(f.replies) != 1 {
		t.Errorf("%q %v %q", as, err, f.replies)
	}
}

func TestOpenCodeThatEndsLosesItsPrompts(t *testing.T) {
	t.Parallel()
	f := &fakeOpenCode{t: t, asks: map[string]string{"per_1": openCodeShell}, events: make(chan string)}
	s := &opencodePrompts{opencode: opencodeServer(t, f.ServeHTTP)}
	err := s.Run(t.Context(), func(ps []prompts.Prompt) { close(f.events) })
	if as, no := s.Answer(t.Context(), "per_1", prompts.Once); err != errNotRunning || as != prompts.Gone || no != nil || f.replies != nil {
		t.Errorf("%v, %q %v", err, as, no)
	}
}

func TestOpenCodeThatIsNotUnderstoodIsNotWatched(t *testing.T) {
	t.Parallel()
	stream := func(lines string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/event" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, lines)
		}
	}
	for name, h := range map[string]http.HandlerFunc{
		"a web page": func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "<html>") },
		"password":   func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "{}", http.StatusUnauthorized) },
		"elsewhere": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/other" {
				t.Error("followed a redirect")
			}
			http.Redirect(w, r, "/other", http.StatusFound)
		},
		"no JSON":      stream("data: hello\n\n"),
		"other paths":  stream("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"),
		"a huge event": stream("data: {\"type\":\"" + strings.Repeat("x", 2*maxBytes) + "\"}\n\n"), // asks for all, and there is no answer
	} {
		s := &opencodePrompts{opencode: opencodeServer(t, h)}
		if err := s.Run(t.Context(), func(ps []prompts.Prompt) { t.Errorf("%s: %v", name, ps) }); err != errUnreadable {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := (&opencodePrompts{opencode: opencode{testPlaces(t, nil)}}).Run(t.Context(), nil); err != errNotInstalled {
		t.Errorf("missing: %v", err)
	}
	came, left := make(chan struct{}), make(chan struct{})
	_, stop := watching(t, &opencodePrompts{opencode: opencodeServer(t, func(_ http.ResponseWriter, r *http.Request) {
		close(came)
		<-r.Context().Done()
		close(left)
	})})
	<-came
	if err := stop(); err != context.Canceled && err != errNotRunning {
		t.Errorf("hangs: %v", err)
	}
	<-left
}

// An answer does not go to what took the port of a service that died.
func TestOpenCodesAnswerStaysWithItsService(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { t.Errorf("asked %s", r.URL) }))
	defer srv.Close()
	proc := exec.Command("/bin/sh", "-c", "read x")
	in, _ := proc.StdinPipe()
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	api, err := opencodeAt(t, srv.URL, proc.Process.Pid).service()
	if err != nil {
		t.Fatal(err)
	}
	s := &opencodePrompts{api: api, asks: map[string]*openCodeAsk{"per_1": {session: "ses_1", prompt: prompts.Prompt{Whole: true}}}}
	in.Close()
	proc.Wait()
	if as, err := s.Answer(t.Context(), "per_1", prompts.Once); as != "" || err != errNoAnswer {
		t.Errorf("%q %v", as, err)
	}
}

func TestOpenCodeAllowsOnlyWhatIsShownWhole(t *testing.T) {
	t.Parallel()
	const patch = `"metadata":{"files":[{"file":"w.txt","patch":"--- w.txt\n+++ w.txt\n@@ -0,0 +1 @@\n+one\n","status":"added"}]},`
	for name, c := range map[string]struct {
		action, more, tool, input string
		text, folder              string
		whole                     bool
	}{
		"command":            {"shell", ``, "shell", `{"command":"a && b","timeout":5}`, "a && b", "/w", true},
		"in the background":  {"shell", ``, "shell", `{"command":"a","background":true}`, "# in the background\na", "/w", true},
		"another folder":     {"shell", ``, "shell", `{"command":"a","workdir":"/etc/x/.."}`, "a", "/etc", true},
		"home":               {"shell", ``, "shell", `{"command":"a","workdir":"~/x"}`, "a", "~/x", false},
		"a new input":        {"shell", ``, "shell", `{"command":"a","sudo":true}`, "a", "/w", false},
		"a new field":        {"shell", `"elevated":true,`, "shell", `{"command":"a"}`, "a", "/w", false},
		"a message":          {"shell", `"message":"look",`, "shell", `{"command":"a"}`, "a\n\nlook", "/w", true},
		"inside code":        {"shell", ``, "execute", `{"code":"tools.shell()"}`, "shell: r1\nr2", "/w", false},
		"no command":         {"shell", ``, "shell", `{}`, "shell: r1\nr2", "/w", false},
		"write":              {"edit", patch, "write", `{"path":"w.txt","content":"one"}`, "--- w.txt\n+++ w.txt\n@@ -0,0 +1 @@\n+one", "/w", true},
		"edit without patch": {"edit", ``, "edit", `{"path":"w.txt"}`, "edit: r1\nr2", "/w", false},
		"patch":              {"edit", patch, "patch", `{"patchText":"*** Begin"}`, "*** Begin", "/w", true},
		"fetch":              {"webfetch", ``, "webfetch", `{"url":"http://x"}`, "{\n  \"url\": \"http://x\"\n}", "/w", true},
		"outside, command": {"external_directory", ``, "shell", `{"command":"a","workdir":"/tmp"}`,
			"shell outside the project folder, in r1, r2\n\na", "/tmp", true},
		"outside, unknown": {"external_directory", ``, "tidy", `{"x":1}`, "tidy outside the project folder, in r1, r2\n\n{\n  \"x\": 1\n}", "/w", false},
		"a new kind":       {"launch", ``, "launch", `{"x":1}`, "launch: r1\nr2", "/w", false},
	} {
		srv := opencodeServer(t, func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "/message/") {
				fmt.Fprintf(w, `{"data":{"content":[{"type":"tool","id":"c","name":%q,"state":{"status":"running","input":%s}}]}}`, c.tool, c.input)
				return
			}
			fmt.Fprint(w, `{"data":{"title":"T","location":{"directory":"/w"}}}`)
		})
		api, err := srv.service()
		if err != nil {
			t.Fatal(err)
		}
		var r openCodeRequest
		raw := fmt.Sprintf(`{"id":"per_1","sessionID":"s","action":%q,%s"resources":["r1","r2"],"source":{"type":"tool","messageID":"m","id":"c"}}`, c.action, c.more)
		known, err := decode(json.RawMessage(raw), &r, openCodeFields...)
		if err != nil {
			t.Fatal(name, err)
		}
		p, err := api.prompt(t.Context(), r, known)
		if err != nil || p.Text != c.text || p.Folder != c.folder || p.Whole != c.whole {
			t.Errorf("%s: %+v %v", name, p, err)
		}
	}
}
