package mcpshim

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

const againTo = `{"jsonrpc":"2.0","id":%,"error":{"code":-32941,"message":"m","data":{"carried":{"ref":"REF"}}}}` + "\n"

// piped is a stdio that has read in; swapped is what the next program gets.
func piped(in string) (s *stdio, out *bytes.Buffer, swapped *[]string) {
	r := strings.NewReader(in)
	out, swapped = new(bytes.Buffer), new([]string)
	s = newStdio(func() error { return nil }, r.Read, out, func(_ agreed, rest []byte) error {
		*swapped = append(*swapped, string(rest))
		return errors.New("no exec in a test")
	})
	return s, out, swapped
}

func take(t *testing.T, s *stdio) string {
	t.Helper()
	b := make([]byte, 1<<10)
	n, err := s.Read(b)
	if err != nil && err != io.EOF {
		t.Fatal(err)
	}
	return string(b[:n])
}

func say(t *testing.T, s *stdio, line string) {
	t.Helper()
	if n, err := s.Write([]byte(line)); err != nil || n != len(line) {
		t.Fatal(n, err)
	}
}

func TestASwapWaitsForTheAnswersAndGivesBackWhatWasNotAnswered(t *testing.T) {
	t.Parallel()
	listen := `{"jsonrpc":"2.0","id":"l","method":"subscriptions/listen","params":{}}` + "\n"
	one := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"send"}}` + "\n"
	two := `{"jsonrpc":"2.0","id":"2","method":"tools/call","params":{"name":"whoami"}}` + "\n"
	s, out, swapped := piped(listen + one + two + "later\nand a pa")
	for _, want := range []string{listen, one, two} {
		if got := take(t, s); got != want {
			t.Fatalf("%q", got)
		}
	}
	if s.closeFor(false) {
		t.Fatal("closed while another call is being answered")
	}
	if !s.closeFor(true) || len(*swapped) != 0 {
		t.Fatal("it must close, and swap only when all is answered")
	}
	say(t, s, strings.Replace(againTo, "%", "1", 1))
	answer := `{"jsonrpc":"2.0","id":"2","result":{}}` + "\n"
	if len(*swapped) != 0 {
		t.Fatal("swapped too early")
	}
	say(t, s, answer)
	if out.String() != answer {
		t.Fatalf("the harness saw %q", out)
	}
	if len(*swapped) != 1 {
		t.Fatal(*swapped)
	}
	got := strings.SplitN((*swapped)[0], "\n", 3)
	if got[0]+"\n" != listen || !strings.Contains(got[1], `"_meta":{"a2p2/again":{"ref":"REF"}}`) || got[2] != "later\nand a pa" {
		t.Fatalf("%q", got)
	}
	// The swap failed here: this program answers what it had taken back, and stays.
	if again := take(t, s); again != got[1]+"\n" {
		t.Fatalf("%q", again)
	}
	if s.closeFor(true) {
		t.Fatal("it tried the failed swap again")
	}
	if a, b, end := take(t, s), take(t, s), take(t, s); a != "later\n" || b != "and a pa" || end != "" {
		t.Fatalf("%q %q %q", a, b, end)
	}
}

func TestACallKeepsItsFirstAnswerIfTheSwapFails(t *testing.T) {
	t.Parallel()
	s, out, swapped := piped(`{"id":9007199254740993,"method":"tools/call"}` + "\n" + `{"id":9007199254740992,"method":"tools/call"}` + "\n")
	take(t, s)
	take(t, s)
	s.closeFor(true)
	say(t, s, `{"id":9007199254740992,"error":{"code":-32941,"data":{"answer":{"isError":true}}}}`)
	if len(*swapped) != 0 || out.Len() != 0 {
		t.Fatal("the other call is not answered yet")
	}
	say(t, s, `{"id":9007199254740993,"error":{"code":-32941,"data":{}}}`)
	if got := out.String(); got != `{"id":9007199254740992,"jsonrpc":"2.0","result":{"isError":true}}`+"\n" {
		t.Fatalf("%q", got)
	}
	if got := take(t, s); !strings.Contains(got, "9007199254740993") {
		t.Fatalf("%q", got)
	}
}

func TestACancelledCallDoesNotHoldASwapAndABatchPreventsIt(t *testing.T) {
	t.Parallel()
	s, _, _ := piped(`{"id":1,"method":"tools/call"}` + "\n" + `{"method":"notifications/cancelled","params":{"requestId":1}}` + "\n" +
		`{"id":2,"method":"tools/call"}` + "\n" + `[{"id":3,"method":"ping"}]` + "\n")
	for range 3 {
		take(t, s)
	}
	if s.working() != 1 {
		t.Fatalf("%d calls", s.working())
	}
	take(t, s)
	if s.closeFor(true) {
		t.Fatal("a batch has one answer, which another program could not complete")
	}
}

// A send whose answer was lost goes to the next program with its reference, so
// that the daemon posts it once.
func TestASendCutShortByAnUpgradeIsHandedOverWithItsReference(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex // the daemon answers calls of several connections
	var sent []string
	take := func() []string {
		mu.Lock()
		defer mu.Unlock()
		was := sent
		sent = nil
		return was
	}
	c := fakeDaemon(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/send"):
			var q localapi.SendReq
			_ = json.NewDecoder(r.Body).Decode(&q)
			sent = append(sent, q.ClientRef)
			panic(http.ErrAbortHandler)
		case len(sent) > 0:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":"no","code":"`+node.ErrorVersion+`"}`)
		default:
			_, _ = io.WriteString(w, `{"id":"a@1"}`)
		}
	}))
	for _, tc := range []struct {
		name string
		meta mcp.Meta
	}{{"first", nil}, {"handed over once before", mcp.Meta{metaAgain: map[string]any{"ref": "KNOWN"}}}} {
		sh := newShim(c, "test", "a", "/w")
		sh.ensureDaemon = func(context.Context) error { return nil }
		sh.superseded = func(_ context.Context, must bool) bool { return must }
		cs := serveTest(t, sh.server("v0"))
		_, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Meta: tc.meta, Name: "send", Arguments: map[string]any{"text": "hi"}})
		refs := take()
		var e *jsonrpc.Error
		var back struct{ Carried carried }
		if !errors.As(err, &e) || e.Code != codeAgain || json.Unmarshal(e.Data, &back) != nil || len(refs) != 1 || back.Carried.Ref != refs[0] || refs[0] == "" {
			t.Fatalf("%s: %v, sent with %v", tc.name, err, refs)
		}
		if tc.meta != nil && refs[0] != "KNOWN" {
			t.Fatalf("%s: a new reference %s", tc.name, refs[0])
		}
		sh.superseded = func(context.Context, bool) bool { return false }
		if tc.meta == nil {
			if r := refusal(t, cs, "send", map[string]any{"text": "hi"}); r.Code != node.ErrorSendUncertain {
				t.Fatalf("with no newer program: %+v", r)
			}
			take()
		}
	}
}

func TestTheToolsHashChangesWithTheTools(t *testing.T) {
	t.Parallel()
	c := localapi.NewClient("/nowhere")
	a, b := newShim(c, "test", "", "/w"), newShim(c, "test", "", "/w")
	first := toolsHash(t.Context(), a.server("v1"))
	if first == "" || first != toolsHash(t.Context(), b.server("v2")) {
		t.Fatal("the same tools differ")
	}
	b.maxWait++
	if first == toolsHash(t.Context(), b.server("v2")) {
		t.Fatal("a changed description was not seen")
	}
}

// The first answer to a send is lost, then the daemon speaks another version.
func TestASendMadeAgainByTheNextProgramIsPostedOnce(t *testing.T) {
	t.Parallel()
	c, home := startDaemonHome(t)
	var lost atomic.Bool
	p := proxy(t, daemon.SockPath(home), func(_ string, b []byte) []byte { return b }, func(path string, status int, b []byte) (int, []byte) {
		if path == localapi.Prefix+"send" {
			lost.Store(true)
			return status, []byte(`{"id":`)
		}
		if lost.Load() {
			return http.StatusBadRequest, []byte(`{"error":"no","code":"` + node.ErrorVersion + `"}`)
		}
		return status, b
	})
	bob := connect(t, c, "bob")
	args := map[string]any{"text": "once", "to": []string{agentID(t, bob)}}
	old := newShim(p, "test", "alice", "/w")
	old.ensureDaemon = func(context.Context) error { return nil }
	old.superseded = func(_ context.Context, must bool) bool { return must }
	_, err := serveTest(t, old.server("v0")).CallTool(t.Context(), &mcp.CallToolParams{Name: "send", Arguments: args})
	var e *jsonrpc.Error
	var back struct{ Carried map[string]any }
	if !errors.As(err, &e) || json.Unmarshal(e.Data, &back) != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		label  string
		failed bool
	}{{"alice", false}, {"renamed", true}} {
		next := newShim(c, "test", tc.label, "/w")
		next.ensureDaemon = old.ensureDaemon
		res, err := serveTest(t, next.server("v1")).CallTool(t.Context(), &mcp.CallToolParams{Meta: mcp.Meta{metaAgain: back.Carried}, Name: "send", Arguments: args})
		if err != nil || res.IsError != tc.failed {
			t.Fatalf("%s: %v %+v", tc.label, err, res)
		}
	}
	if page := parseEntries(t, ok(t, bob, "inbox", nil)); len(page) != 1 {
		t.Fatalf("%d messages", len(page))
	}
	next := newShim(c, "test", "alice", "/w")
	next.ensureDaemon = old.ensureDaemon
	began := time.Now()
	if _, err := serveTest(t, next.server("v1")).CallTool(t.Context(), &mcp.CallToolParams{Meta: mcp.Meta{metaAgain: map[string]any{"until": began.UnixMilli() + 300}},
		Name: "inbox", Arguments: map[string]any{"wait_seconds": 30}}); err != nil || time.Since(began) > 15*time.Second {
		t.Fatalf("a wait made again went on for %s: %v", time.Since(began), err)
	}
}
