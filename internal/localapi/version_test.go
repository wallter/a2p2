package localapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

// TestADaemonOfAPI2RefusesAProgramOfAnotherVersionButStillStops: a call
// an a2p2 binary of another API version makes (POST /v1/<name> or /v3/...)
// is answered 400 with code version_mismatch and the sentence that says to
// run a2p2 stop; GET /version gives the build; an unknown /v2 call is not
// taken for a version mismatch; and the client's stop, a normal versioned
// call, stops a daemon that reports another build — how an upgrade stops
// the old daemon (D91, D111).
// Requirements: A1
func TestADaemonOfAPI2RefusesAProgramOfAnotherVersionButStillStops(t *testing.T) {
	a, _ := newPair(t)
	stops := make(chan struct{}, 4)
	dir, err := os.MkdirTemp(sockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	l, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: Handler(a.s, Info{Version: "t", Stop: func() { stops <- struct{}{} }})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	c := NewClient(filepath.Join(dir, "s"))
	stopped := func(how string) {
		t.Helper()
		select {
		case <-stops:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s did not stop the daemon", how)
		}
	}
	do := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequestWithContext(context.Background(), method, "http://a2p2"+path, strings.NewReader(body))
		res, err := c.hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("%s %s: not JSON: %s", method, path, raw)
		}
		return res.StatusCode, m
	}
	for _, p := range []string{"/v1/send", "/v1/status", "/v1/inbox", "/v3/status"} {
		st, m := do(http.MethodPost, p, `{}`)
		if st != http.StatusBadRequest || m["code"] != node.ErrorVersion || m["retryable"] != false ||
			!strings.Contains(m["error"].(string), "the a2p2 daemon is version t and this program is") ||
			!strings.Contains(m["error"].(string), "run `a2p2 stop`") {
			t.Fatalf("%s: %d %v", p, st, m)
		}
	}
	if st, m := do(http.MethodGet, VersionPath, ""); st != http.StatusOK || m["version"] != "t" {
		t.Fatalf("version: %d %v", st, m)
	}
	long := Prefix + strings.Repeat("x", 4000)
	if st, m := do(http.MethodPost, long, `{}`); st != http.StatusNotFound || m["code"] != node.ErrorInvalid || len(m["error"].(string)) > 100 {
		t.Fatalf("unknown call: %d %v", st, m)
	}
	var unknown *Error
	if err := c.Call(context.Background(), "no/such", Empty{}, nil); !errors.As(err, &unknown) || !unknown.Unknown {
		t.Fatalf("the client does not tell a call the daemon lacks: %v", err)
	}
	// The client's stop is a normal versioned call like every other, so a
	// client of one build stops a daemon that reports another build. That
	// is how an upgrade works here: a2p2 stop (the new binary) stops the
	// running daemon (the old build), then the binary is replaced.
	prev := Program
	Program = "a-new-build"
	t.Cleanup(func() { Program = prev })
	if err := c.Call(context.Background(), "stop", nil, nil); err != nil {
		t.Fatal(err)
	}
	stopped("the client's stop")
}

// Exercise the probe without any versioned status or room routes.
type versionReply struct {
	code int
	body string
}

func (v versionReply) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodGet || r.URL.Path != "/version" {
		return nil, errors.New("unexpected version probe")
	}
	return &http.Response{StatusCode: v.code, Status: http.StatusText(v.code), Body: io.NopCloser(strings.NewReader(v.body))}, nil
}

func TestDaemonVersionRequiresOneUsableReply(t *testing.T) {
	for _, tc := range []struct {
		code       int
		body, want string
	}{
		{200, `{"version":"v1.2.3","extra":true}`, "v1.2.3"},
		{404, `{"version":"v1.2.3"}`, ""},
		{200, `{"version":" "}`, ""},
		{200, `{"version":"dev","api_prefix":2}`, ""},
		{200, `{"version":"dev","features":[false]}`, ""},
		{200, `{}`, ""},
		{200, `{"version":`, ""},
		{200, `{"version":"dev"} {}`, ""},
		{200, `{"version":"dev"}` + strings.Repeat(" ", 1<<20), ""},
	} {
		c := Client{hc: &http.Client{Transport: versionReply{tc.code, tc.body}}}
		got, err := c.DaemonVersion(t.Context())
		if got.Version != tc.want || got.APIPrefix != "" || got.Features != nil || (err != nil) != (tc.want == "") {
			t.Fatalf("status %d (%d bytes): got %+v, %v", tc.code, len(tc.body), got, err)
		}
	}
}

// TestVersionAdvertisesOnlyBuildAndLocalCapabilities checks that upgrade
// tooling sees the same features as status without a machine or room ID.
func TestVersionAdvertisesOnlyBuildAndLocalCapabilities(t *testing.T) {
	a, _ := newPair(t)
	st, err := a.c.BriefStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://a2p2"+VersionPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.c.withKey(req)
	resp, err := a.c.hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var fields map[string]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&fields); err != nil {
		t.Fatal(err)
	}
	var f []string
	if len(fields) != 3 || fields["version"] == nil || string(fields["api_prefix"]) != `"/v2/"` || json.Unmarshal(fields["features"], &f) != nil || !slices.Equal(f, st.Features) || !slices.Contains(f, "seen_next") {
		t.Fatalf("version fields: %v, status features: %v", fields, st.Features)
	}
}

func TestVersionPreservesReportedCapabilities(t *testing.T) {
	for _, features := range []string{`[]`, `["future_feature"]`} {
		body := `{"version":"dev","api_prefix":"/v3/","features":` + features + `}`
		c := Client{hc: &http.Client{Transport: versionReply{200, body}}}
		got, err := c.DaemonVersion(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(got)
		if err != nil || string(encoded) != body {
			t.Fatalf("reported %s, retained %s, err %v", body, encoded, err)
		}
	}
}
