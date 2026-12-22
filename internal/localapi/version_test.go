package localapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

func TestADaemonOfAPI2RefusesAProgramOfAnotherVersionButStillStops(t *testing.T) {
	a, _ := newPair(t)
	stops := make(chan struct{}, 4)
	c := serveLocalAPI(t, Handler(a.s, Info{Version: "t", Stop: func() { stops <- struct{}{} }}))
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
	if err := c.Call(context.Background(), "no/such", Empty{}, nil); !IsVersion(err) {
		t.Fatalf("the client does not tell a call the daemon lacks: %v", err)
	}

	prev := Program
	Program = "a-new-build"
	t.Cleanup(func() { Program = prev })
	if err := c.Call(context.Background(), "stop", nil, nil); err != nil {
		t.Fatal(err)
	}
	stopped("the client's stop")
}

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

func TestVersionAdvertisesOnlyBuildAndLocalCapabilities(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

func TestRequireFeaturesRefusesOnceAndNamesWhatIsMissing(t *testing.T) {
	t.Parallel()
	if err := RequireFeatures(features(), FeatureInboxSnapshot, FeatureWaitMark); err != nil {
		t.Fatal(err)
	}
	err := RequireFeatures([]string{FeatureInboxFilters}, FeatureInboxFilters, FeatureInboxSnapshot, FeatureWaitMark)
	if !IsVersion(err) || !strings.Contains(err.Error(), FeatureInboxSnapshot+", "+FeatureWaitMark) || strings.Contains(err.Error(), FeatureInboxFilters) || !strings.Contains(err.Error(), "a2p2 stop") {
		t.Fatalf("refusal: %v", err)
	}
	if !IsVersion(RequireFeatures(nil, FeatureGroupWake)) {
		t.Fatal("no features advertised must refuse")
	}
}

func TestInboxQueryNeedsOnlyWhatItUses(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		q    InboxReq
		want []string
	}{
		{InboxReq{}, nil},
		{InboxReq{From: []string{"a"}}, []string{FeatureInboxFilters}},
		{InboxReq{NotFirst: []string{"a"}}, []string{FeatureInboxFilters, FeatureInboxNotFirst}},
		{InboxReq{WaitMark: true, Snapshot: true}, []string{FeatureInboxFilters, FeatureWaitMark, FeatureInboxSnapshot}},
	} {
		if got := tc.q.Needs(); !slices.Equal(got, tc.want) {
			t.Errorf("%+v needs %v, want %v", tc.q, got, tc.want)
		}
	}
}

func TestInboxRoomsRequireDaemonSupport(t *testing.T) {
	t.Parallel()
	if (InboxReq{Room: "local"}).Needs() != nil {
		t.Fatal("single room needs a feature")
	}
	for _, q := range []InboxReq{{}, {WaitMark: true}, {Snapshot: true}} {
		q.Rooms = []string{"team", "local"}
		if err := RequireFeatures(features(), q.Needs()...); err != nil {
			t.Fatal(err)
		}
		err := RequireFeatures([]string{FeatureInboxFilters, FeatureInboxSnapshot, FeatureWaitMark}, q.Needs()...)
		if err == nil || RefusalOf(err).Code != node.ErrorVersion || !strings.Contains(err.Error(), "inbox_rooms") || !strings.Contains(err.Error(), "a2p2 stop") {
			t.Fatalf("missing restart guidance: %v", err)
		}
	}
}
