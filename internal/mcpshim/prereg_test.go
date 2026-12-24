package mcpshim

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestALeadBriefsAWorkerBeforeItsSessionStartsAndTheWorkerReadsItFirst(t *testing.T) {
	t.Parallel()
	for _, spelling := range []string{"bare", "with machine"} {
		t.Run(spelling, func(t *testing.T) {
			briefWorkerFirst(t, spelling == "bare")
		})
	}
}

func briefWorkerFirst(t *testing.T, bare bool) {
	t.Helper()
	c := startDaemon(t)
	lead := connect(t, c, "lead")
	machine := strings.TrimPrefix(agentID(t, lead), "lead@")
	worker := "worker@" + machine
	to := worker
	if bare {
		to = "worker"
	}
	ok(t, lead, "send", map[string]any{"text": "room-wide before"})
	s := ok(t, lead, "send", map[string]any{"text": "your brief", "to": []string{to}})
	var r struct {
		Note string `json:"note"`
	}
	if err := json.Unmarshal([]byte(s), &r); err != nil {
		t.Fatal(err)
	}
	if want := "May not read it soon: " + worker + " (has not used a2p2 yet)."; r.Note != want {
		t.Fatalf("send note %q, want %q", r.Note, want)
	}
	w := connect(t, c, "worker")
	if who := ok(t, w, "whoami", nil); !strings.Contains(who, `"unread":1`) {
		t.Fatalf("whoami %s", who)
	}
	es := parseEntries(t, ok(t, w, "inbox", nil))
	if len(es) != 1 || es[0].Text != "your brief" {
		t.Fatalf("first inbox %+v", es)
	}
	if s := ok(t, lead, "send", map[string]any{"text": "again", "to": []string{to}}); strings.Contains(s, `"note"`) {
		t.Fatalf("a send to a worker that is there: %s", s)
	}
}
