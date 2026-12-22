package localapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func rawCall(t *testing.T, c *Client, name, body string) (int, map[string]any, string) {
	t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, "http://a2p2"+Prefix+name, strings.NewReader(body))
	res, err := c.hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("%s: not a JSON object: %s", name, raw)
	}
	return res.StatusCode, m, string(raw)
}

func TestEveryRefusalCarriesAStableCodeAndWhetherRetryingCanHelp(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	ctx := context.Background()
	alice := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "alice", Cwd: "/w/alice"}).ID
	bob := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "bob", Cwd: "/w/bob"}).ID
	direct := call[SendResp](t, a.c, "send", SendReq{Agent: alice, Text: "for bob", To: []string{bob}}).ID
	plain := call[SendResp](t, a.c, "send", SendReq{Agent: alice, Text: "for all"}).ID
	j := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	for _, x := range []struct {
		name, body, code string
		retry            bool
		says             string
	}{
		{"send", `{"agent":`, node.ErrorInvalid, false, "bad request"},
		{"send", j(SendReq{Agent: alice, Text: "x", Room: "nowhere"}), node.ErrorNotFound, false, `no room "nowhere" here`},
		{"ack", j(AckReq{Agent: bob, ID: strings.Repeat("0", 32)}), node.ErrorNotFound, false, "no message"},
		{"ack", j(AckReq{Agent: bob, ID: plain}), node.ErrorNotAllowed, false, "not addressed to you"},
		{"ack", j(AckReq{Agent: alice, ID: direct}), node.ErrorNotAllowed, false, "you wrote this message"},
		{"ack", j(AckReq{Agent: bob, ID: direct}), node.ErrorNotShown, false, "read it first"},
		{"inbox", j(InboxReq{Agent: "ghost@" + a.id[:8]}), node.ErrorNotRegistered, true, "not registered"},
		{"send", j(SendReq{Agent: alice, Text: strings.Repeat("x", 20000)}), node.ErrorTooLarge, false, "too long"},
		{"room/invite", j(InviteReq{Room: "local"}), node.ErrorNotAllowed, false, "local room"},
		{"room/leave", j(RoomReq{Room: "local"}), node.ErrorNotAllowed, false, "cannot be left"},
		{"confirm", j(ConfirmReq{ID: "q_nope", Approve: true}), node.ErrorNotFound, false, "no such request"},
	} {
		status, m, raw := rawCall(t, a.c, x.name, x.body)
		if status != http.StatusBadRequest || len(m) != 3 || m["code"] != x.code || m["retryable"] != x.retry ||
			!strings.Contains(m["error"].(string), x.says) {
			t.Errorf("%s %s: %d %s, want code %s retryable %v saying %q", x.name, x.body, status, raw, x.code, x.retry, x.says)
		}
		err := a.c.Call(ctx, x.name, json.RawMessage(x.body), nil)
		var e *Error
		if x.body != `{"agent":` && (!asError(err, &e) || e.Code != x.code || e.Retryable != x.retry || e.Error() != m["error"]) {
			t.Errorf("%s: client error %#v", x.name, err)
		}
	}

	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "protocol", "07-local-api-and-cli.md"))
	if err != nil {
		t.Fatal(err)
	}
	sec := string(doc)
	for _, c := range node.ErrorCodes {
		if !strings.Contains(sec, "`"+c+"`") {
			t.Errorf("PROTOCOL section 7 does not list code %s", c)
		}
	}

	r := RefusalOf(NewClient("/nonexistent.sock").Call(ctx, "status", nil, nil))
	if r.Code != node.ErrorUnavailable || !r.Retryable || r.Error == "" {
		t.Errorf("unreachable: %+v", r)
	}
}

func asError(err error, e **Error) bool {
	x, ok := err.(*Error)
	*e = x
	return ok
}

func TestResponsesWriteAngleBracketsAndAmpersandsAsWritten(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	alice := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "alice", Cwd: "/w/alice"}).ID
	text := `if a < b && c > d { "<script>" }`
	call[SendResp](t, a.c, "send", SendReq{Agent: alice, Text: text})
	raw, err := a.c.CallRaw(context.Background(), "history", HistoryReq{Room: "local"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	escaped := []byte(`\` + "u00")
	if !bytes.Contains(raw, []byte(`if a < b && c > d { \"<script>\" }`)) || bytes.Contains(raw, escaped) {
		t.Fatalf("history = %s", raw)
	}
}

func TestAWaitCutShortByTheDaemonStoppingSaysSoAndCanBeRepeated(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"inbox", "alerts"} {
		a, _ := newPair(t)
		id := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "w", Cwd: "/w/w"}).ID
		dir, err := os.MkdirTemp(sockTemp(), "a2p2")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
		l, err := net.Listen("unix", filepath.Join(dir, "s"))
		if err != nil {
			t.Fatal(err)
		}
		stop, stopped := context.WithCancel(context.Background())
		defer stopped()
		srv := &http.Server{Handler: Handler(a.s, Info{Version: "t"}), BaseContext: func(net.Listener) context.Context { return stop }}
		go srv.Serve(l)
		t.Cleanup(func() { srv.Close() })
		c := NewClient(filepath.Join(dir, "s"))
		done := make(chan error, 1)
		go func() { done <- c.Call(context.Background(), name, map[string]any{"agent": id, "wait_ms": 60000}, nil) }()
		select {
		case err := <-done:
			t.Fatalf("%s returned before the daemon stopped: %v", name, err)
		case <-time.After(300 * time.Millisecond):
		}
		stopped()
		select {
		case err := <-done:
			var e *Error
			if !asError(err, &e) || e.Code != node.ErrorUnavailable || !e.Retryable || e.Error() != DaemonStoppedText {
				t.Fatalf("%s cut short: %#v", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s kept waiting after the daemon stopped", name)
		}
	}
}

type startupReply string

func (s startupReply) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusServiceUnavailable, Status: "503 Service Unavailable", Body: io.NopCloser(strings.NewReader(string(s)))}, nil
}

func TestLegacyStartupReplyIsRetryable(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		body, code string
		retry      bool
	}{
		{"starting or stopping", node.ErrorUnavailable, true},
		{`{"code":"internal","error":"other","retryable":false}`, node.ErrorInternal, false},
	} {
		c := Client{hc: &http.Client{Transport: startupReply(tc.body)}}
		_, err := c.BriefStatus(t.Context())
		var reply *Error
		if !errors.As(err, &reply) || reply.Code != tc.code || reply.Retryable != tc.retry {
			t.Fatalf("%q: %#v", tc.body, err)
		}
	}
}
