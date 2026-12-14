package web

import (
	"encoding/json"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

// The page's snapshot carries what each local agent is doing (D116): a
// message preview only when the request asks, a metric never reported as
// null and not 0.
func TestStateCarriesAgentStatusWithLastOnlyForPreviews(t *testing.T) {
	e := setup(t)
	e.agent(t, "alice")
	e.agent(t, "quiet")
	used, text := int64(42), "all done"
	if err := e.s.ReportAgentStatus(e.ctx, node.StatusReport{Agent: "alice", Session: "s", State: node.StateIdle,
		Context: &node.ContextReport{Used: &used}, Last: &text}); err != nil {
		t.Fatal(err)
	}
	if err := e.s.ReportAgentStatus(e.ctx, node.StatusReport{Agent: "quiet", State: node.StateWorking}); err != nil {
		t.Fatal(err)
	}
	get := func(path string) []map[string]any {
		t.Helper()
		c, b := e.do(t, "GET", path, nil, nil)
		var st struct {
			AgentStatus []map[string]any `json:"agent_status"`
		}
		if c != 200 || json.Unmarshal(b, &st) != nil || st.AgentStatus == nil {
			t.Fatalf("%s: %d %s", path, c, b)
		}
		return st.AgentStatus
	}
	for _, path := range []string{"/api/state", "/api/state?previews=0"} {
		for _, a := range get(path) {
			if _, ok := a["last"]; ok {
				t.Fatalf("%s served last: %v", path, a)
			}
		}
	}
	as := get("/api/state?previews=1")
	if len(as) != 2 || as[0]["agent"] != "alice" || as[1]["agent"] != "quiet" {
		t.Fatalf("%v", as)
	}
	if l, _ := as[0]["last"].(map[string]any); l["text"] != text {
		t.Fatalf("last %v", as[0]["last"])
	}
	ctx, _ := as[0]["context"].(map[string]any)
	if ctx["used"] != float64(42) || ctx["limit"] != nil {
		t.Fatalf("context %v: an unreported limit is null", ctx)
	}
	q := as[1]
	for _, k := range []string{"context", "usage", "model", "doing"} {
		if v, ok := q[k]; !ok || v != nil {
			t.Fatalf("%s = %v (present %v), want null", k, v, ok)
		}
	}
	if q["state"] != "working" || q["harness"] != "test" {
		t.Fatalf("%v", q)
	}
}

func TestStateHasAnEmptyAgentStatusWhenNoneReported(t *testing.T) {
	e := setup(t)
	_, b := e.do(t, "GET", "/api/state", nil, nil)
	var st map[string]json.RawMessage
	if json.Unmarshal(b, &st) != nil || string(st["agent_status"]) != "[]" {
		t.Fatalf("agent_status = %s", st["agent_status"])
	}
}
