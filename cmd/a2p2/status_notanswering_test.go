package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
)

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

func TestStatusSaysAMachineThatIsNotAnsweringAndWhatTriesItNow(t *testing.T) {
	t.Parallel()
	far := strings.Repeat("cd", 32)
	addr := "10.0.0.5:7443"
	quiet := []localapi.Peer{{Node: far, Name: "far", Addrs: []string{addr},
		LastHeard: time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339)}}
	if out := statusWithPeers(t, quiet); !strings.Contains(out, "not answering since") ||
		!strings.Contains(out, "; a2p2 net check tries it now") {
		t.Fatalf("quiet peer:\n%s", out)
	}
	healthy := []localapi.Peer{{Node: far, Name: "far", Addrs: []string{addr},
		LastHeard: time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)}}
	if out := statusWithPeers(t, healthy); !strings.Contains(out, "last heard") ||
		strings.Contains(out, "not answering") {
		t.Fatalf("healthy peer:\n%s", out)
	}
}

func TestStatusSaysThatMessagesWaitForAMachineWithAnotherVersion(t *testing.T) {
	t.Parallel()
	peers := []localapi.Peer{{Node: strings.Repeat("ef", 32), Name: "far", OtherVersion: true}}
	if out := statusWithPeers(t, peers); !strings.Contains(out, "between this machine and far") ||
		!strings.Contains(out, "Update a2p2 on the older one") {
		t.Fatalf("a machine with another version:\n%s", out)
	}
}

func TestStatusSaysAMachineWhoseJoinWaitsWaitsForYourConfirm(t *testing.T) {
	t.Parallel()
	far := strings.Repeat("ef", 32)
	peers := []localapi.Peer{{Node: far, Name: "far", WaitsConfirm: true,
		LastHeard: time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339)}}
	if out := statusWithPeers(t, peers); !strings.Contains(out, "waits for your a2p2 confirm") ||
		strings.Contains(out, "not answering") {
		t.Fatalf("waiting peer:\n%s", out)
	}
}

func TestStatusSaysAMachineRecentlyAdmittedJoinedAndNotHeardFromYet(t *testing.T) {
	t.Parallel()
	far := strings.Repeat("ab", 32)
	addr := "10.0.0.5:7443"
	joined := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	out := statusWithPeers(t, []localapi.Peer{{Node: far, Name: "far", Addrs: []string{addr}, Joined: joined}})
	if !strings.Contains(out, "joined "+clock(joined)+", not heard from yet") {
		t.Fatalf("recently joined peer:\n%s", out)
	}
	out = statusWithPeers(t, []localapi.Peer{{Node: far, Name: "far", Addrs: []string{addr}}})
	if !strings.Contains(out, "not heard from in this run") {
		t.Fatalf("old joining peer:\n%s", out)
	}
}
