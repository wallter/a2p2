package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// answer answers one call with v; every other call goes to the daemon.
func answer(path string, v any) func(http.Handler) http.Handler {
	return func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == path {
				_ = json.NewEncoder(w).Encode(v)
				return
			}
			h.ServeHTTP(w, r)
		})
	}
}

// status leaves out agents not seen for a while and counts them; --json
// keeps every one.
func TestStatusLeavesOutFinishedAgentsAndJSONKeepsThem(t *testing.T) {
	now := time.Now()
	st := localapi.Status{Agents: []store.Agent{{ID: "busy@0a0a0a0a", Harness: "claude", LastSeen: now}}}
	for i := range 3 {
		st.Agents = append(st.Agents, store.Agent{ID: fmt.Sprintf("done%d@0a0a0a0a", i), Harness: "claude", LastSeen: now.Add(-node.AgentRecentFor - time.Hour)})
	}
	d := newDaemonForCLIWith(t, answer("/v2/status", st))
	out, _, err := d.run(t, false, "", "status")
	if err != nil || !strings.Contains(out, "busy@0a0a0a0a") || strings.Contains(out, "done") || !strings.Contains(out, "and 3 not seen for") {
		t.Fatalf("status: %v\n%s", err, out)
	}
	out, _, err = d.run(t, false, "", "status", "--json")
	for i := range 3 {
		if id := fmt.Sprintf("done%d@0a0a0a0a", i); err != nil || !strings.Contains(out, id) {
			t.Fatalf("status --json lacks %s: %v\n%s", id, err, out)
		}
	}
}

// status caps recent agents in text output and collapses identical seen/active times.
func TestStatusCapsRecentAgentsAndDeduplicatesTimestamps(t *testing.T) {
	now := time.Now().Truncate(time.Minute)
	st := localapi.Status{}
	for i := range maxStatusAgents + 4 {
		st.Agents = append(st.Agents, store.Agent{
			ID: fmt.Sprintf("w%02d@0a0a0a0a", i), Harness: "opencode",
			LastSeen: now.Add(-time.Duration(i) * time.Minute), LastActive: now.Add(-time.Duration(i) * time.Minute),
		})
	}
	st.Agents = append(st.Agents, store.Agent{
		ID: "old0@0a0a0a0a", Harness: "opencode", LastSeen: now.Add(-node.AgentRecentFor - time.Hour),
	})
	d := newDaemonForCLIWith(t, answer("/v2/status", st))
	out, _, err := d.run(t, false, "", "status")
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !strings.Contains(out, "w00@0a0a0a0a") || strings.Contains(out, fmt.Sprintf("w%02d@0a0a0a0a", maxStatusAgents)) {
		t.Fatalf("expected cap at %d agents:\n%s", maxStatusAgents, out)
	}
	if !strings.Contains(out, "and 5 more (1 not seen for") {
		t.Fatalf("missing omitted count:\n%s", out)
	}
	if strings.Contains(out, "seen "+now.Local().Format("Jan 02 15:04")+", active "+now.Local().Format("Jan 02 15:04")) {
		t.Fatalf("repeated identical seen/active timestamp:\n%s", out)
	}
}

// joinTokenTextLabeled prints plain labels cleanly (no \u2068 escapes),
// escapes control/bidi characters once, and isolates RTL labels on their own line.
func TestJoinTokenTextLabeledFormatsAndIsolatesRoomLabels(t *testing.T) {
	base := localapi.AcceptResp{State: "signed", Room: "r_abc", Role: "member"}
	if got := joinTokenTextLabeled(base, "design-review"); got != `joined room "design-review" (r_abc) as member.` || strings.Contains(got, `\u`) {
		t.Fatalf("plain label = %q", got)
	}
	if got := joinTokenTextLabeled(base, "a\u202eb"); got != `joined room "a\u{202e}b" (r_abc) as member.` {
		t.Fatalf("bidi control = %q", got)
	}
	if got := joinTokenTextLabeled(base, "שלום"); !strings.Contains(got, `joined room "[1]" (r_abc) as member.`) || !strings.Contains(got, "\n  [1] שלום") {
		t.Fatalf("rtl label = %q", got)
	}
}

// send says on stderr, not stdout, which machines have gone quiet.
func TestSendSaysOnStderrWhichMachineIsQuiet(t *testing.T) {
	d := newDaemonForCLIWith(t, answer("/v2/send", localapi.SendResp{ID: "m1", To: []string{"bob@2b802b12"},
		Quiet: []localapi.QuietMachine{{Machine: "2b802b12", LastHeard: "2026-11-28T19:51:23.719Z"}}}))
	out, serr, err := d.run(t, false, "", "send", "--as", "alice", "--to", "bob@2b802b12", "hi")
	if err != nil || !strings.Contains(serr, "2b802b12 (last 2026-11-28T19:51Z)") || strings.Contains(out, "2026-11-28") {
		t.Fatalf("send: %v\nstdout %s\nstderr %s", err, out, serr)
	}
}
