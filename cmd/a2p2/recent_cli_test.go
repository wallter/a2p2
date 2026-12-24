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

func TestStatusLeavesOutFinishedAgentsAndAllKeepsThem(t *testing.T) {
	t.Parallel()
	now := time.Now()
	st := localapi.Status{Agents: []store.Agent{{ID: "busy@0a0a0a0a", Harness: "claude", LastSeen: now}}}
	for i := range 3 {
		st.Agents = append(st.Agents, store.Agent{ID: fmt.Sprintf("done%d@0a0a0a0a", i), Harness: "claude", LastSeen: now.Add(-node.IdleAfter - time.Hour)})
	}
	d := newDaemonForCLIWith(t, answer(localapi.Prefix+"status", st))
	out, _, err := d.run(t, false, "", "status")
	if err != nil || !strings.Contains(out, "busy@0a0a0a0a") || strings.Contains(out, "done") || !strings.Contains(out, "and 3 not active in") {
		t.Fatalf("status: %v\n%s", err, out)
	}
	short, _, err := d.run(t, false, "", "status", "--json")
	if err != nil || strings.Contains(short, "done") || !strings.Contains(short, `"agents_omitted":3`) || !strings.HasPrefix(short, `{"node":`) {
		t.Fatalf("status --json: %v\n%s", err, short)
	}
	for _, args := range [][]string{{"--all"}, {"--all", "--json"}} {
		out, _, err = d.run(t, false, "", "status", args...)
		for i := range 3 {
			if id := fmt.Sprintf("done%d@0a0a0a0a", i); err != nil || !strings.Contains(out, id) {
				t.Fatalf("status %v lacks %s: %v\n%s", args, id, err, out)
			}
		}
	}
}

func TestStatusCapsRecentAgentsAndDeduplicatesTimestamps(t *testing.T) {
	t.Parallel()
	now := time.Now().Truncate(time.Minute)
	st := localapi.Status{}
	for i := range maxStatusAgents + 4 {
		st.Agents = append(st.Agents, store.Agent{
			ID: fmt.Sprintf("w%02d@0a0a0a0a", i), Harness: "opencode",
			LastSeen: now.Add(-time.Duration(i) * time.Minute), LastActive: now.Add(-time.Duration(i) * time.Minute),
		})
	}
	st.Agents = append(st.Agents, store.Agent{
		ID: "old0@0a0a0a0a", Harness: "opencode", LastSeen: now.Add(-node.IdleAfter - time.Hour),
	})
	d := newDaemonForCLIWith(t, answer(localapi.Prefix+"status", st))
	out, _, err := d.run(t, false, "", "status")
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !strings.Contains(out, "w00@0a0a0a0a") || strings.Contains(out, fmt.Sprintf("w%02d@0a0a0a0a", maxStatusAgents)) {
		t.Fatalf("expected cap at %d agents:\n%s", maxStatusAgents, out)
	}
	if !strings.Contains(out, "and 5 more (1 not active in") {
		t.Fatalf("missing omitted count:\n%s", out)
	}
	if strings.Contains(out, "seen "+now.Local().Format("Jan 02 15:04")+", active "+now.Local().Format("Jan 02 15:04")) {
		t.Fatalf("repeated identical seen/active timestamp:\n%s", out)
	}
}

func TestJoinTokenTextLabeledFormatsAndIsolatesRoomLabels(t *testing.T) {
	t.Parallel()
	base := localapi.AcceptResp{State: "signed", Room: "r_abc", Role: "member"}
	if got := joinText(base, "design-review"); got != `joined room "design-review" (r_abc) as member.`+
		"\nSay hello: a2p2 send --room design-review \"@everyone hello\"" || strings.Contains(got, `\u`) {
		t.Fatalf("plain label = %q", got)
	}
	if got := joinText(base, "a\u202eb"); !strings.HasPrefix(got, `joined room "a\u{202e}b" (r_abc) as member.`) ||
		!strings.Contains(got, "send --room r_abc ") {
		t.Fatalf("bidi control = %q", got)
	}
	if got := joinText(base, "שלום"); !strings.Contains(got, `joined room "[1]" (r_abc) as member.`) || !strings.Contains(got, "\n  [1] שלום") {
		t.Fatalf("rtl label = %q", got)
	}
}

func TestSendSaysOnStderrWhichMachineIsQuiet(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLIWith(t, answer(localapi.Prefix+"send", localapi.SendResp{ID: "m1", To: []string{"bob@2b802b12"},
		Quiet: []localapi.QuietMachine{{Machine: "2b802b12", LastHeard: "2026-11-28T19:51:23.719Z"}}}))
	out, serr, err := d.run(t, false, "", "send", "--as", "alice", "--to", "bob@2b802b12", "hi")
	if err != nil || !strings.Contains(serr, "2b802b12 (last 2026-11-28T19:51Z)") || strings.Contains(out, "2026-11-28") {
		t.Fatalf("send: %v\nstdout %s\nstderr %s", err, out, serr)
	}
}
