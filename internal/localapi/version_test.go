package localapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

// TestADaemonOfAPI2RefusesAProgramOfAnotherVersionButStillStops: a call
// an a2p2 binary of API 1 makes (POST /v1/<name>) is answered 400 with
// code version_mismatch and the sentence that says to run a2p2 stop, which
// such binaries print; their stop (POST /v1/stop) still stops the daemon;
// GET /version gives the build and API; an unknown /v2 call is not taken
// for a version mismatch (D91).
// Requirements: A1
func TestADaemonOfAPI2RefusesAProgramOfAnotherVersionButStillStops(t *testing.T) {
	a, _ := newPair(t)
	do := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequestWithContext(context.Background(), method, "http://a2p2"+path, strings.NewReader(body))
		res, err := a.c.hc.Do(req)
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
	if st, m := do(http.MethodGet, VersionPath, ""); st != http.StatusOK || m["version"] != "t" || m["api"] != float64(API) {
		t.Fatalf("version: %d %v", st, m)
	}
	if st, m := do(http.MethodPost, Prefix+"nope", `{}`); st != http.StatusNotFound || m["code"] != node.ErrorInvalid {
		t.Fatalf("unknown call: %d %v", st, m)
	}
	if st, _ := do(http.MethodPost, StopPath, `{}`); st != http.StatusOK {
		t.Fatalf("stop: %d", st)
	}
	// The client's own stop uses StopPath, so it stops a daemon of any API.
	if err := a.c.Call(context.Background(), "stop", nil, nil); err != nil {
		t.Fatal(err)
	}
}
