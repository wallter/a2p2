package localapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

type versionReply struct {
	code int
	body string
}

func (v versionReply) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodGet || r.URL.Path != "/version" {
		return nil, errors.New("unexpected version probe")
	}
	return &http.Response{StatusCode: v.code, ContentLength: int64(len(v.body)), Status: http.StatusText(v.code), Body: io.NopCloser(strings.NewReader(v.body))}, nil
}

func TestDaemonVersionRequiresOneUsableReply(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		code       int
		body, want string
	}{
		{200, `{"version":"v1.2.3","extra":true}`, "v1.2.3"},
		{404, `{"version":"v1.2.3"}`, ""},
		{200, `{"version":" "}`, ""},
		{200, `{"version":"dev","api":"3"}`, ""},
		{200, `{}`, ""},
		{200, `{"version":`, ""},
		{200, `{"version":"dev"} {}`, ""},
		{200, `{"version":"dev"}` + strings.Repeat(" ", 1<<20), ""},
	} {
		c := Client{hc: &http.Client{Transport: versionReply{tc.code, tc.body}}}
		got, err := c.DaemonVersion(t.Context())
		if got.Version != tc.want || got.API != 0 || (err != nil) != (tc.want == "") {
			t.Fatalf("status %d (%d bytes): got %+v, %v", tc.code, len(tc.body), got, err)
		}
	}
}

func TestADaemonAndAProgramOfOtherNumbersRefuseEachOtherButStillStop(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	stops := make(chan struct{}, 4)
	h := Handler(a.s, Info{Version: "t", Stop: func() { stops <- struct{}{} }})
	c := serveLocalAPI(t, h)
	post := func(path string) (int, apiError) {
		t.Helper()
		res, err := c.hc.Post("http://a2p2"+path, "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var e apiError
		if err := json.NewDecoder(res.Body).Decode(&e); err != nil {
			t.Fatal(path, err)
		}
		return res.StatusCode, e
	}
	for _, p := range []string{"/v1/send", "/v2/inbox_wake", "/v2/register", "/v4/status"} {
		if st, e := post(p); st != http.StatusBadRequest || e.Code != node.ErrorVersion || e.Retryable || !strings.Contains(e.Error, "start your agent session again") {
			t.Fatalf("%s: %d %+v", p, st, e)
		}
	}
	if st, e := post(Prefix + strings.Repeat("x", 4000)); st != http.StatusNotFound || e.Code != node.ErrorInvalid || len(e.Error) > 100 {
		t.Fatalf("unknown call: %d %+v", st, e)
	}
	if v, err := c.DaemonVersion(t.Context()); err != nil || v != (VersionResp{"t", API}) {
		t.Fatalf("%+v %v", v, err)
	}
	if err := c.Call(t.Context(), "no/such", Empty{}, nil); !IsVersion(err) || !strings.Contains(err.Error(), "(t) has no call no/such: if it is older") {
		t.Fatalf("a call that a daemon of another build lacks: %v", err)
	}
	for _, path := range []string{StopPath, callPath("stop")} { // of any other a2p2, and of this one
		if st, _ := post(path); st != http.StatusOK {
			t.Fatal(path, st)
		}
		select {
		case <-stops:
		case <-time.After(5 * time.Second):
			t.Fatal("not stopped")
		}
	}
}

func TestTheRefusalSaysWhichOfTheTwoIsOlder(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		reply, want string
	}{
		{`{"version":"v9","api":99}`, "(dev) is older than the running a2p2 daemon (v9): start it again"},
		{`{"version":"v0.19.0","api_prefix":"/v2/"}`, "daemon (v0.19.0) is older than this a2p2 (dev): run a2p2 stop"},
	} {
		c := Client{hc: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			code, body := http.StatusBadRequest, `{"error":"x","code":"version_mismatch"}`
			if r.URL.Path == VersionPath {
				code, body = http.StatusOK, tc.reply
			}
			return &http.Response{StatusCode: code, ContentLength: int64(len(body)), Body: io.NopCloser(strings.NewReader(body))}, nil
		})}}
		if err := c.Call(t.Context(), "send", SendReq{}, nil); !IsVersion(err) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v, want %q", err, tc.want)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
