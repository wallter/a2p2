package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// statusWithPeers runs a2p2 status against a daemon whose answer lists the
// given peers, as if they were its other machines.
func statusWithPeers(t *testing.T, peers []localapi.Peer) string {
	t.Helper()
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/status") {
				h.ServeHTTP(w, r)
				return
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			var st localapi.Status
			if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
				t.Error(err)
			}
			st.Peers = peers
			b, _ := json.Marshal(st)
			for k, v := range rec.Header() {
				w.Header()[k] = v
			}
			w.Header().Del("Content-Length")
			w.Write(b)
		})
	})
	out, _, err := d.run(t, false, "", "status")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// status says of a machine that fails or that it has not heard from for an
// hour that it is not answering, since when, and what tries it now; one it
// heard from lately is left as last heard.
func TestStatusSaysAMachineThatIsNotAnsweringAndWhatTriesItNow(t *testing.T) {
	far := strings.Repeat("cd", 32)
	addr := "10.0.0.5:7443"
	failing := []localapi.Peer{{Node: far, Name: "far", Addrs: []string{addr},
		Transport: &localapi.Transport{Transport: "pinned", Failure: "pinned: dial tcp: i/o timeout", FailedAt: "2026-12-12T10:00:00Z"}}}
	if out := statusWithPeers(t, failing); !strings.Contains(out, "not answering since") ||
		!strings.Contains(out, "; a2p2 net check tries it now") {
		t.Fatalf("failing peer:\n%s", out)
	}
	// Heard, but not for more than node.QuietAfter: not answering, since
	// it was last heard.
	quiet := []localapi.Peer{{Node: far, Name: "far", Addrs: []string{addr},
		LastHeard: time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339)}}
	if out := statusWithPeers(t, quiet); !strings.Contains(out, "not answering since") ||
		!strings.Contains(out, "; a2p2 net check tries it now") {
		t.Fatalf("unheard peer:\n%s", out)
	}
	// Heard lately: last heard, and nothing said of answering.
	healthy := []localapi.Peer{{Node: far, Name: "far", Addrs: []string{addr},
		LastHeard: time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)}}
	if out := statusWithPeers(t, healthy); !strings.Contains(out, "last heard") ||
		strings.Contains(out, "not answering") {
		t.Fatalf("healthy peer:\n%s", out)
	}
}

// status says of a machine whose join waits for this machine's person that
// it waits for the confirm, what the person must do, not of it answering
// or not.
func TestStatusSaysAMachineWhoseJoinWaitsWaitsForYourConfirm(t *testing.T) {
	far := strings.Repeat("ef", 32)
	peers := []localapi.Peer{{Node: far, Name: "far", WaitsConfirm: true,
		LastHeard: time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339)}}
	if out := statusWithPeers(t, peers); !strings.Contains(out, "waits for your a2p2 confirm") ||
		strings.Contains(out, "not answering") {
		t.Fatalf("waiting peer:\n%s", out)
	}
}

// status says of a machine this machine has not heard from since it joined
// recently that it joined and has not been heard from yet, and leaves out
// the transport lines that say failing; once the joining is old, status
// says what it always has (D109).
func TestStatusSaysAMachineRecentlyAdmittedJoinedAndNotHeardFromYet(t *testing.T) {
	far := strings.Repeat("ab", 32)
	addr := "10.0.0.5:7443"
	fail := &localapi.Transport{Transport: "pinned", Failure: "pinned: dial tcp: i/o timeout", FailedAt: "2026-12-12T10:00:00Z"}
	joined := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	out := statusWithPeers(t, []localapi.Peer{{Node: far, Name: "far", Addrs: []string{addr}, Joined: joined, Transport: fail}})
	if !strings.Contains(out, "joined "+clock(joined)+", not heard from yet") {
		t.Fatalf("recently joined peer:\n%s", out)
	}
	if strings.Contains(out, "not answering") || strings.Contains(out, "failing since") {
		t.Fatalf("recently joined peer says failing:\n%s", out)
	}
	// Joined long ago: not answering since, and the transport failing,
	// as before.
	old := time.Now().Add(-2 * node.RecentlyAdmittedFor).UTC().Format(time.RFC3339)
	out = statusWithPeers(t, []localapi.Peer{{Node: far, Name: "far", Addrs: []string{addr}, Joined: old, Transport: fail}})
	if !strings.Contains(out, "not answering since") || !strings.Contains(out, "failing since") {
		t.Fatalf("old joining peer:\n%s", out)
	}
}
