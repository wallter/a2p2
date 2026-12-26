//go:build unix

package sessions

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/prompts"
)

// fakeCodex is a server with one thread, t1, that waits for an approval. It
// sends requests only to who joined, and again to each who joins.
type fakeCodex struct {
	t       *testing.T
	thread  string            // more fields of t1
	pending []string          // messages for who joins
	decided func(int, string) // is told each decision, and says what follows
	rights  string            // whether the feature is on
	greet   func(net.Conn)    // before the threads

	mu    sync.Mutex
	conn  net.Conn
	calls []string
}

func (f *fakeCodex) say(messages ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, m := range messages {
		f.conn.Write(frame(0x81, m))
	}
}

func (f *fakeCodex) called() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeCodex) serve(conn net.Conn, r *bufio.Reader) {
	f.mu.Lock()
	f.conn = conn
	f.mu.Unlock()
	io.WriteString(conn, switching)
	for {
		_, b, err := readFrame(r)
		if err != nil {
			return
		}
		var m struct {
			ID     *int
			Method string
			Params json.RawMessage
			Result struct{ Decision string }
		}
		if string(b) == "ping" {
			m.Method = "pong"
		} else if err := json.Unmarshal(b, &m); err != nil {
			f.t.Errorf("%q: %v", b, err)
			return
		}
		f.mu.Lock()
		f.calls = append(f.calls, strings.TrimSpace(m.Method+" "+string(m.Params)+m.Result.Decision))
		f.mu.Unlock()
		if m.ID == nil {
			continue
		}
		result := map[string]string{"initialize": codexHello, "thread/loaded/list": `{"data":["t1"]}`, "thread/unsubscribe": `{"status":"unsubscribed"}`,
			"thread/read": codexThreadJSON("t1", f.thread), "thread/resume": `{"thread":{}}`,
			"experimentalFeature/list": `{"data":[{"name":"exec_permission_approvals","enabled":` + cmp.Or(f.rights, "false") + `}]}`}[m.Method]
		switch {
		case m.Method == "":
			f.decided(*m.ID, m.Result.Decision)
			continue
		case result == "":
			f.t.Errorf("called %s", m.Method)
		case m.Method == "thread/loaded/list" && f.greet != nil:
			f.greet(conn)
		case m.Method == "thread/resume":
			f.say(f.pending...)
		}
		f.say(fmt.Sprintf(`{"id":%d,"result":%s}`, *m.ID, result))
	}
}

const (
	codexWaits = `"status":{"type":"active","activeFlags":["waitingOnApproval"]}`
	codexWorks = `{"method":"thread/status/changed","params":{"threadId":"t1","status":{"type":"active","activeFlags":[]}}}`
)

func codexAsks(id int, item, method, more string) string {
	return fmt.Sprintf(`{"id":%d,"method":"item/%s/requestApproval","params":{"threadId":"t1","turnId":"u","itemId":%q,"startedAtMs":1798161433202%s}}`, id, method, item, more)
}

func codexResolved(id int) string {
	return fmt.Sprintf(`{"method":"serverRequest/resolved","params":{"threadId":"t1","requestId":%d}}`, id)
}

func codexEnded(item, status string) string {
	return fmt.Sprintf(`{"method":"item/completed","params":{"threadId":"t1","turnId":"u","item":{"id":%q,"type":"commandExecution","status":%q}}}`, item, status)
}

// As codex 0.178.0 asked.
const codexCommand = `,"kind":"command","environmentId":"local","reason":"May I?","command":"/bin/bash -lc 'a && b'","cwd":"/w/sub",` +
	`"commandActions":[{"type":"unknown","command":"a"}],"proposedExecpolicyAmendment":["a"],"availableDecisions":["accept",{"acceptWithExecpolicyAmendment":{}},"cancel"]`

// watching runs a source and hands out each list it shows.
func watching(t *testing.T, s prompts.Source) (lists chan []prompts.Prompt, stop func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	lists = make(chan []prompts.Prompt, 100)
	ended := make(chan error, 1)
	go func() { ended <- s.Run(ctx, func(ps []prompts.Prompt) { lists <- ps }) }()
	stop = sync.OnceValue(func() error {
		cancel()
		select {
		case err := <-ended:
			return err
		case <-time.After(5 * time.Second):
			t.Error("Run did not end")
			return nil
		}
	})
	t.Cleanup(func() { stop() })
	return lists, stop
}

// until waits for a list of n prompts.
func until(t *testing.T, lists chan []prompts.Prompt, n int) []prompts.Prompt {
	t.Helper()
	for {
		select {
		case ps := <-lists:
			if len(ps) == n {
				return ps
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no list of %d", n)
		}
	}
}

func watchCodex(t *testing.T, f *fakeCodex) (*codexPrompts, chan []prompts.Prompt, func() error) {
	f.t = t
	if f.thread == "" {
		f.thread = codexWaits
	}
	if f.pending == nil {
		f.pending = []string{codexAsks(0, "i1", "commandExecution", codexCommand)}
	}
	s := &codexPrompts{codex: codexServer(t, f.serve), settle: 100 * time.Millisecond, stay: 150 * time.Millisecond}
	lists, stop := watching(t, s)
	return s, lists, stop
}

func TestCodexPromptIsJoinedAnsweredAndLeft(t *testing.T) {
	t.Parallel()
	f := &fakeCodex{greet: func(c net.Conn) {
		c.Write(frame(0x89, "ping"))
		c.Write(frame(0x81, `{"method":"x","params":"`+strings.Repeat("y", 3*maxBytes)+`"}`)) // is skipped
	}}
	f.decided = func(int, string) { f.say(codexResolved(0), codexWorks, codexEnded("i1", "completed")) }
	s, lists, _ := watchCodex(t, f)
	p := until(t, lists, 1)[0]
	if p.Session != "t1" || p.Name != "first words" || p.Folder != "/w/sub" || p.Tool != "command" || !p.Whole ||
		p.Text != "/bin/bash -lc 'a && b'\n\nReason given: May I?" || p.Since.Unix() != 1798161433 {
		t.Errorf("%+v", p)
	}
	if as, err := s.Answer(t.Context(), p.ID, prompts.Once); as != prompts.Done || err != nil {
		t.Errorf("%q %v", as, err)
	}
	for deadline := time.Now().Add(5 * time.Second); !slices.Contains(f.called(), `thread/unsubscribe {"threadId":"t1"}`); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the thread is not left")
		}
	}
	// Nothing else is said to Codex, and nothing that would change a setting.
	want := []string{`initialize {"clientInfo":{"name":"a2p2","title":"a2p2","version":"1"}}`, "initialized", `thread/loaded/list {"limit":101}`, "pong",
		`thread/read {"threadId":"t1"}`, `thread/read {"threadId":"t1"}`, `experimentalFeature/list {"limit":1000,"threadId":"t1"}`,
		`thread/resume {"excludeTurns":true,"threadId":"t1"}`, "accept", `thread/unsubscribe {"threadId":"t1"}`}
	if got := f.called(); !slices.Equal(got, want) {
		t.Errorf("called\n%s", strings.Join(got, "\n"))
	}
}

func TestCodexFirstAnswerCounts(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		v    prompts.Verdict
		then []string
		want prompts.Outcome
	}{
		"allowed":                       {prompts.Once, []string{codexResolved(0)}, prompts.Done}, // it runs for long
		"denied":                        {prompts.Deny, []string{codexResolved(0), codexWorks, codexEnded("i1", "declined")}, prompts.Done},
		"allowed, but denied before":    {prompts.Once, []string{codexResolved(0), codexEnded("i1", "declined")}, prompts.Already},
		"denied, but allowed before":    {prompts.Deny, []string{codexResolved(0), codexWorks}, prompts.Already},
		"denied, but has run meanwhile": {prompts.Deny, []string{codexResolved(0), codexEnded("i1", "completed")}, prompts.Already},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := &fakeCodex{}
			f.decided = func(id int, d string) {
				if id != 0 || d != map[prompts.Verdict]string{prompts.Once: "accept", prompts.Deny: "decline"}[c.v] {
					t.Errorf("decided %d %s", id, d)
				}
				f.say(c.then...)
			}
			s, lists, _ := watchCodex(t, f)
			p := until(t, lists, 1)[0]
			if as, err := s.Answer(t.Context(), p.ID, c.v); as != c.want || err != nil {
				t.Errorf("%q %v", as, err)
			}
		})
	}
}

// Codex says that the request is settled, and how its command ended. Neither comes
// first by a rule.
func TestCodexSaysThatTheCommandEndedBeforeThatTheRequestIsSettled(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		v     prompts.Verdict
		ended string
		more  []string
		want  prompts.Outcome
	}{
		"allowed":                    {prompts.Once, "completed", []string{codexResolved(0), codexWorks}, prompts.Done},
		"denied":                     {prompts.Deny, "declined", []string{codexResolved(0), codexWorks}, prompts.Done},
		"allowed, but denied before": {prompts.Once, "declined", []string{codexWorks, codexResolved(0)}, prompts.Already},
		"denied, but allowed before": {prompts.Deny, "completed", []string{codexWorks, codexResolved(0)}, prompts.Already},
		"allowed, and only the end":  {prompts.Once, "completed", nil, prompts.Done},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := &fakeCodex{}
			f.decided = func(int, string) { f.say(append([]string{codexEnded("i1", c.ended)}, c.more...)...) }
			s, lists, _ := watchCodex(t, f)
			p := until(t, lists, 1)[0]
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			if as, err := s.Answer(ctx, p.ID, c.v); as != c.want || err != nil {
				t.Errorf("%q %v", as, err)
			}
			if as, err := s.Answer(ctx, p.ID, c.v); as != prompts.Already || err != nil {
				t.Errorf("again: %q %v", as, err)
			}
		})
	}
}

func TestCodexPromptGoesAwayWhenItsCommandEnded(t *testing.T) {
	t.Parallel()
	f := &fakeCodex{}
	s, lists, _ := watchCodex(t, f)
	p := until(t, lists, 1)[0]
	f.say(codexEnded("i1", "declined")) // in the terminal
	until(t, lists, 0)
	if as, err := s.Answer(t.Context(), p.ID, prompts.Once); as != prompts.Already || err != nil || slices.Contains(f.called(), "accept") {
		t.Errorf("%q %v", as, err)
	}
}

func TestCodexPromptAnsweredInTheTerminalGoesAway(t *testing.T) {
	t.Parallel()
	for name, news := range map[string]string{"resolved": codexResolved(0), "only the state": codexWorks} {
		f := &fakeCodex{}
		s, lists, _ := watchCodex(t, f)
		p := until(t, lists, 1)[0]
		f.say(news)
		until(t, lists, 0)
		if as, err := s.Answer(t.Context(), p.ID, prompts.Once); as != prompts.Already || err != nil || slices.Contains(f.called(), "accept") {
			t.Errorf("%s: %q %v", name, as, err)
		}
	}
}

// Codex tells of more rights for a command only to clients of its experimental API.
func TestCodexCommandWithUntoldRightsIsOnlyDenied(t *testing.T) {
	t.Parallel()
	f := &fakeCodex{rights: "true"}
	s, lists, _ := watchCodex(t, f)
	p := until(t, lists, 1)[0]
	if as, err := s.Answer(t.Context(), p.ID, prompts.Once); p.Whole || as != "" || err == nil || slices.Contains(f.called(), "accept") {
		t.Errorf("%+v %q %v", p, as, err)
	}
}

func TestCodexThatEndsLosesItsPrompts(t *testing.T) {
	t.Parallel()
	f := &fakeCodex{pending: []string{codexAsks(0, "i1", "commandExecution", codexCommand), codexAsks(1, "i2", "commandExecution", codexCommand)}}
	f.decided = func(int, string) { f.conn.Close() }
	s, lists, _ := watchCodex(t, f)
	ps := until(t, lists, 2)
	if as, err := s.Answer(t.Context(), ps[0].ID, prompts.Once); err == nil || as != "" {
		t.Errorf("an answer without a word back: %q %v", as, err)
	}
	for lost := false; !lost; {
		select {
		case now := <-lists:
			lost = slices.ContainsFunc(now, func(p prompts.Prompt) bool { return p.Lost && p.ID == ps[1].ID })
		case <-time.After(5 * time.Second):
			t.Fatal("the other prompt is not lost")
		}
	}
	if as, err := s.Answer(t.Context(), ps[1].ID, prompts.Once); as != prompts.Gone || err != nil {
		t.Errorf("%q %v", as, err)
	}
}

// Only a thread that waits is joined, and a request for something else is left
// to the terminal without a word, since an error would be an answer.
func TestCodexIsLeftAloneOtherwise(t *testing.T) {
	t.Parallel()
	for name, f := range map[string]*fakeCodex{
		"idle":      {thread: `"status":{"type":"idle"}`},
		"question":  {thread: `"status":{"type":"active","activeFlags":["waitingOnUserInput"]}`},
		"ephemeral": {thread: codexWaits + `,"ephemeral":true`},
		"other kinds": {pending: []string{codexAsks(3, "i", "permissions", `,"cwd":"/w","permissions":{}`),
			`{"id":4,"method":"item/tool/requestUserInput","params":{"threadId":"t1"}}`, `{"id":5,"method":"mcpServer/elicitation/request","params":{"threadId":"t1"}}`,
			`{"id":6,"method":"item/commandExecution/requestApproval","params":{"threadId":"t2","itemId":"i","command":"x","cwd":"/"}}`,
			`{"id":7,"method":"item/commandExecution/requestApproval","params":{"threadId":["t1"],"itemId":"i","command":"x","cwd":"/"}}`}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f.decided = func(id int, d string) { t.Errorf("answered %d %q", id, d) }
			_, lists, stop := watchCodex(t, f)
			resumed := func() bool {
				return slices.ContainsFunc(f.called(), func(c string) bool { return strings.HasPrefix(c, "thread/resume") })
			}
			// The join may take longer than the pause in which nothing is to happen.
			for by := time.Now().Add(5 * time.Second); name == "other kinds" && !resumed() && time.Now().Before(by); {
				time.Sleep(time.Millisecond)
			}
			time.Sleep(100 * time.Millisecond)
			if err := stop(); err != context.Canceled || len(lists) != 0 {
				t.Errorf("%v, %d lists", err, len(lists))
			}
			if joined := resumed(); joined != (name == "other kinds") {
				t.Errorf("joined: %v", joined)
			}
		})
	}
}

func TestCodexThatIsNotUnderstoodIsNotWatched(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		serve func(net.Conn, *bufio.Reader)
		want  string
	}{
		"garbage": {func(c net.Conn, _ *bufio.Reader) { io.WriteString(c, "hello\r\n\r\n") }, errUnreadable.Error()},
		"too old": {answerCalls(t, map[string]string{"initialize": codexHello}), "its server 0.178.0 " + errUnreadable.Error()},
		"ends":    {func(net.Conn, *bufio.Reader) {}, errUnreadable.Error()},
	} {
		s := &codexPrompts{codex: codexServer(t, c.serve)}
		if err := s.Run(t.Context(), func(ps []prompts.Prompt) { t.Errorf("%s: %v", name, ps) }); err == nil || err.Error() != c.want {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := (&codexPrompts{codex: codex{testPlaces(t, nil)}}).Run(t.Context(), nil); err != errNotInstalled {
		t.Errorf("missing: %v", err)
	}
	// One that hangs holds nothing up when the caller leaves.
	came, left := make(chan struct{}), make(chan struct{})
	_, stop := watching(t, &codexPrompts{codex: codexServer(t, func(c net.Conn, r *bufio.Reader) {
		io.WriteString(c, switching)
		close(came)
		io.Copy(io.Discard, r)
		close(left)
	})})
	<-came
	if err := stop(); err != context.Canceled {
		t.Errorf("hangs: %v", err)
	}
	<-left
}
