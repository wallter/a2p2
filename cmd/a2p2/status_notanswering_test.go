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

func statusWithPeers(t *testing.T, peers []localapi.Peer) string {
	t.Helper()
	out, _, err := runWithStatus(t, func(st *localapi.Status) { st.Peers = peers }, "status")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// runWithStatus runs a command against a daemon whose status is edited on its way.
func runWithStatus(t *testing.T, edit func(*localapi.Status), args ...string) (string, string, error) {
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
			edit(&st)
			b, _ := json.Marshal(st)
			for k, v := range rec.Header() {
				w.Header()[k] = v
			}
			w.Header().Del("Content-Length")
			w.Write(b)
		})
	})
	return d.run(t, false, "", args[0], args[1:]...)
}

func TestStatusAndDoctorSayTheSameOfAMachineNotHeardFrom(t *testing.T) {
	t.Parallel()
	ago := func(d time.Duration) string { return time.Now().Add(-d).UTC().Format(time.RFC3339) }
	for name, tc := range map[string]struct {
		heard, joined, started string
		off, confirm           bool
		mark, want             string
	}{
		"heard a minute ago":      {heard: ago(time.Minute), mark: "ok  ", want: "last heard " + clock(ago(time.Minute))[:12]},
		"silent for two hours":    {heard: ago(2 * time.Hour), mark: "warn", want: "not heard from since "},
		"silent for a day":        {heard: ago(25 * time.Hour), mark: "warn", want: "not heard from since "},
		"never, daemon is new":    {started: ago(time.Minute), mark: "skip", want: "not heard from in this run"},
		"never, daemon ran a day": {started: ago(25 * time.Hour), mark: "warn", want: "not heard from since "},
		"admitted a minute ago":   {started: ago(25 * time.Hour), joined: ago(time.Minute), mark: "skip", want: "not heard from yet"},
		"networking is off":       {heard: ago(25 * time.Hour), off: true, mark: "skip", want: "networking is off"},
		"its join waits":          {heard: ago(2 * time.Hour), confirm: true, mark: "skip", want: "waits for your a2p2 confirm"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			edit := func(st *localapi.Status) {
				st.Network = localapi.Network{State: node.NetworkOutbound}
				if tc.off {
					st.Network.State = node.NetworkOff
				}
				st.ListenersSince = tc.started
				st.Peers = []localapi.Peer{{Node: strings.Repeat("cd", 32), Name: "far", LastHeard: tc.heard, Joined: tc.joined, WaitsConfirm: tc.confirm}}
			}
			status, _, err := runWithStatus(t, edit, "status")
			if err != nil || !strings.Contains(status, tc.want) {
				t.Errorf("status lacks %q: %v\n%s", tc.want, err, status)
			}
			doctor, _, _ := runWithStatus(t, edit, "doctor")
			for _, l := range strings.Split(doctor, "\n") {
				if strings.Contains(l, "machine far") {
					if !strings.HasPrefix(l, tc.mark) || !strings.Contains(l, tc.want) || strings.Contains(l, "warning:") {
						t.Errorf("doctor: %q, want %s and %q", l, tc.mark, tc.want)
					}
					return
				}
			}
			t.Errorf("doctor does not name the machine:\n%s", doctor)
		})
	}
}

func TestDoctorFailsWhenTheListenerCouldNotStart(t *testing.T) {
	t.Parallel()
	why := "not listening: listen tcp 0.0.0.0:7423: bind: address already in use"
	busy := func(st *localapi.Status) {
		st.Network = localapi.Network{State: node.NetworkOn, Applied: node.NetworkOutbound, Reason: why}
	}
	out, _, err := runWithStatus(t, busy, "doctor")
	if err == nil || !strings.Contains(err.Error(), "network") || !strings.Contains(out, "FAIL  network") ||
		!strings.Contains(out, why) || !strings.Contains(out, "a2p2 net on ADDR") {
		t.Fatalf("doctor: %v\n%s", err, out)
	}
	changing := func(st *localapi.Status) {
		st.Network = localapi.Network{State: node.NetworkOn, Applied: node.NetworkOutbound, Reason: "being applied"}
	}
	if out, _, _ := runWithStatus(t, changing, "doctor"); strings.Contains(out, "FAIL  network") {
		t.Fatalf("a decision that is being applied fails doctor:\n%s", out)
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
}
