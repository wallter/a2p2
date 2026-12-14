package localapi

import (
	"context"
	"testing"
)

func TestAgentStatusReportAndListRoundTrip(t *testing.T) {
	a, _ := newPair(t)
	ctx := context.Background()
	call[Empty](t, a.c, "register", RegisterReq{Harness: "test", Label: "alice", Cwd: "/w/alice"})
	s, in, out, cost := "Bash: make", int64(7), int64(9), 1.25
	used, limit := int64(100), int64(1000)
	last, model := "all done", "m-1"
	req := AgentStatusReq{Agent: "alice", Session: "s1", State: "working", Doing: &s, Model: &model}
	req.Context = &AgentStatusContext{Used: &used, Limit: &limit}
	req.Usage = &AgentStatusUsage{Input: &in, Output: &out, CostUSD: &cost}
	req.Last = &last
	if err := a.c.ReportAgentStatus(ctx, req); err != nil {
		t.Fatal(err)
	}
	got, err := a.c.AgentStatuses(ctx, false)
	if err != nil || len(got) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	v := got[0]
	if v.Agent != "alice" || v.Harness != "test" || v.State != "working" || *v.Doing != s || *v.Model != model ||
		*v.Context.Used != 100 || *v.Context.Limit != 1000 || *v.Usage.CostUSD != 1.25 || *v.Usage.Input != 7 || v.Last != nil {
		t.Fatalf("status %+v", v)
	}
	got, _ = a.c.AgentStatuses(ctx, true)
	if got[0].Last == nil || got[0].Last.Text != last {
		t.Fatalf("previews: %+v", got[0])
	}
}

func TestAgentStatusReportForAnUnregisteredLabelIsNotAnError(t *testing.T) {
	a, _ := newPair(t)
	ctx := context.Background()
	for _, who := range []string{"ghost", "human"} {
		if err := a.c.ReportAgentStatus(ctx, AgentStatusReq{Agent: who, State: "working"}); err != nil {
			t.Fatalf("%s: %v", who, err)
		}
	}
	if got, err := a.c.AgentStatuses(ctx, true); err != nil || len(got) != 0 {
		t.Fatalf("%+v %v", got, err)
	}
	// eligibility first: a bad state for such a label is dropped too
	if err := a.c.ReportAgentStatus(ctx, AgentStatusReq{Agent: "ghost", State: "dancing"}); err != nil {
		t.Fatal(err)
	}
	call[Empty](t, a.c, "register", RegisterReq{Harness: "test", Label: "alice", Cwd: "/w/alice"})
	userError(t, a.c, "agent_status", AgentStatusReq{Agent: "alice", State: "dancing"})
}

func TestAgentStatusListIsAnEmptyArrayNotNull(t *testing.T) {
	a, _ := newPair(t)
	if _, m, raw := rawCall(t, a.c, "agent_status/list", `{}`); m["agents"] == nil {
		t.Fatalf("agents must be [], got %s", raw)
	}
}
