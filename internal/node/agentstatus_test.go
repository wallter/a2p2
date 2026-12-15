package node

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

type statusEnv struct {
	*surfEnv
	clock time.Time
	mu    sync.Mutex
}

func newStatusEnv(t *testing.T) *statusEnv {
	t.Helper()
	e := &statusEnv{clock: time.Unix(1_800_000_000, 0)}
	e.surfEnv = newSurf(t)
	e.surfEnv.now = func() time.Time { e.mu.Lock(); defer e.mu.Unlock(); return e.clock }
	e.surfEnv.restart()
	e.agent("alice")
	return e
}

func (e *statusEnv) advance(d time.Duration) { e.mu.Lock(); e.clock = e.clock.Add(d); e.mu.Unlock() }

func (e *statusEnv) report(r StatusReport) {
	e.t.Helper()
	if err := e.s.ReportAgentStatus(context.Background(), r); err != nil {
		e.t.Fatal(err)
	}
}

func (e *statusEnv) get(label string) (AgentStatusView, bool) {
	for _, v := range e.s.AgentStatuses(true) {
		if v.Agent == label {
			return v, true
		}
	}
	return AgentStatusView{}, false
}

func (e *statusEnv) must(label string) AgentStatusView {
	e.t.Helper()
	v, ok := e.get(label)
	if !ok {
		e.t.Fatalf("no status for %s", label)
	}
	return v
}

func sp(s string) *string   { return &s }
func ip(n int64) *int64     { return &n }
func fp(f float64) *float64 { return &f }

func TestAgentStatusReportForAnUnknownLabelIsDroppedWithoutError(t *testing.T) {
	e := newStatusEnv(t)
	e.report(StatusReport{Agent: "nobody", State: StateWorking})
	e.report(StatusReport{Agent: HumanLabel, State: StateWorking})
	// eligibility is checked before the state: no error, even for a bad one
	for _, who := range []string{"nobody", "human"} {
		if err := e.s.ReportAgentStatus(context.Background(), StatusReport{Agent: who, State: "dancing"}); err != nil {
			t.Fatalf("%s: %v", who, err)
		}
	}
	e.report(StatusReport{Agent: "HUMAN", State: StateWorking})
	if got := e.s.AgentStatuses(true); len(got) != 0 {
		t.Fatalf("kept %+v", got)
	}
}

func TestAgentStatusRefusesABadState(t *testing.T) {
	e := newStatusEnv(t)
	if err := e.s.ReportAgentStatus(context.Background(), StatusReport{Agent: "alice", State: "dancing"}); err == nil {
		t.Fatal("a bad state was accepted")
	}
}

func TestAgentStatusAbsentFieldsKeepTheirValues(t *testing.T) {
	e := newStatusEnv(t)
	e.report(StatusReport{Agent: "alice", Session: "s1", State: StateWorking, Doing: sp("Bash: make"), Model: sp("m1"),
		Context: &ContextReport{Used: ip(10), Limit: ip(100)}, Usage: &UsageReport{CostUSD: fp(1.5)}, Last: sp("hi")})
	e.advance(time.Second)
	e.report(StatusReport{Agent: "alice", Session: "s1", Context: &ContextReport{Used: ip(20)}, Usage: &UsageReport{Input: ip(7)}})
	v := e.must("alice")
	if v.State != StateWorking || v.Doing == nil || *v.Doing != "Bash: make" || *v.Model != "m1" || v.Last == nil || v.Last.Text != "hi" {
		t.Fatalf("lost a value: %+v", v)
	}
	if *v.Context.Used != 20 || *v.Context.Limit != 100 {
		t.Fatalf("context %+v", v.Context)
	}
	if *v.Usage.CostUSD != 1.5 || *v.Usage.Input != 7 || v.Usage.Output != nil || v.Usage.Scope != "session" {
		t.Fatalf("usage %+v", v.Usage)
	}
}

func TestAgentStatusAMetricIsNullUntilReportedNotZero(t *testing.T) {
	e := newStatusEnv(t)
	e.report(StatusReport{Agent: "alice", State: StateIdle})
	v := e.must("alice")
	if v.Context != nil || v.Usage != nil || v.Model != nil || v.Doing != nil || v.Last != nil {
		t.Fatalf("zeroed values: %+v", v)
	}
}

func TestAgentStatusANewSessionResetsDoingContextUsageAndLast(t *testing.T) {
	e := newStatusEnv(t)
	e.report(StatusReport{Agent: "alice", Session: "s1", State: StateWorking, Doing: sp("x"), Model: sp("m1"),
		Context: &ContextReport{Used: ip(1)}, Usage: &UsageReport{CostUSD: fp(2)}, Last: sp("old")})
	e.report(StatusReport{Agent: "alice", Session: "s2", Context: &ContextReport{Limit: ip(5)}})
	v := e.must("alice")
	if v.Doing != nil || v.Usage != nil || v.Last != nil || v.Context.Used != nil || *v.Context.Limit != 5 {
		t.Fatalf("not reset: %+v", v)
	}
	if *v.Model != "m1" {
		t.Fatal("the model is not part of the reset")
	}
}

func TestAgentStatusLeavingWorkingClearsDoing(t *testing.T) {
	e := newStatusEnv(t)
	e.report(StatusReport{Agent: "alice", State: StateWorking, Doing: sp("x")})
	e.report(StatusReport{Agent: "alice", State: StateWaiting})
	if v := e.must("alice"); v.Doing != nil || v.State != StateWaiting {
		t.Fatalf("%+v", v)
	}
}

func TestAgentStatusOnlyAStateReportMovesStateAt(t *testing.T) {
	e := newStatusEnv(t)
	e.report(StatusReport{Agent: "alice", State: StateWorking})
	first := e.must("alice")
	e.advance(time.Minute)
	e.report(StatusReport{Agent: "alice", Context: &ContextReport{Used: ip(3)}})
	v := e.must("alice")
	if *v.StateAt != *first.StateAt || v.SeenAt != first.SeenAt+60_000 || v.Context.At != v.SeenAt {
		t.Fatalf("state_at %d seen_at %d context at %d, first %+v", *v.StateAt, v.SeenAt, v.Context.At, first)
	}
}

func TestAgentStatusAWorkingAgentWithNoStateReportIsServedUnknown(t *testing.T) {
	e := newStatusEnv(t)
	e.report(StatusReport{Agent: "alice", State: StateWorking})
	at := *e.must("alice").StateAt
	e.advance(DefaultStatusStale - time.Second)
	// a metric report does not keep it alive
	e.report(StatusReport{Agent: "alice", Context: &ContextReport{Used: ip(3)}})
	if v := e.must("alice"); v.State != StateWorking {
		t.Fatalf("early: %s", v.State)
	}
	e.advance(time.Second)
	v := e.must("alice")
	if v.State != StateUnknown || *v.StateAt != at {
		t.Fatalf("%s at %d, want unknown at %d", v.State, *v.StateAt, at)
	}
	e.report(StatusReport{Agent: "alice", State: StateWorking})
	if e.must("alice").State != StateWorking {
		t.Fatal("a state report revives it")
	}
}

func TestAgentStatusOnlyWorkingGoesStale(t *testing.T) {
	e := newStatusEnv(t)
	e.report(StatusReport{Agent: "alice", State: StateWaiting})
	e.advance(5 * DefaultStatusStale)
	if v := e.must("alice"); v.State != StateWaiting {
		t.Fatalf("%s", v.State)
	}
}

func TestAgentStatusTheStaleTimeIsConfigurable(t *testing.T) {
	b := NewAgentBoard(time.Minute)
	now := time.Unix(1_800_000_000, 0)
	b.apply(now, "h", StatusReport{Agent: "a", State: StateWorking})
	reports, _ := b.snapshot(now.Add(time.Minute), false)
	if got := reports[0].State; got != StateUnknown {
		t.Fatal(got)
	}
	if got := NewAgentBoard(0).stale; got != DefaultStatusStale {
		t.Fatal(got)
	}
}

func TestAgentStatusAnEndedEntryIsDroppedAfterADay(t *testing.T) {
	e := newStatusEnv(t)
	e.report(StatusReport{Agent: "alice", State: StateEnded})
	e.advance(EndedKept - time.Second)
	if _, ok := e.get("alice"); !ok {
		t.Fatal("dropped early")
	}
	e.report(StatusReport{Agent: "alice", Context: &ContextReport{Used: ip(1)}}) // a final metric, heard from
	e.advance(EndedKept - time.Second)
	if _, ok := e.get("alice"); !ok {
		t.Fatal("dropped 24 h after state_at though heard from since")
	}
	e.advance(time.Second)
	if _, ok := e.get("alice"); ok {
		t.Fatal("kept 24 h after it was last heard from")
	}
}

func TestAgentStatusDoingAndLastAreCappedOnARuneBoundary(t *testing.T) {
	e := newStatusEnv(t)
	e.report(StatusReport{Agent: "alice", State: StateWorking, Doing: sp(strings.Repeat("é", 500)), Last: sp(strings.Repeat("世", 5000))})
	v := e.must("alice")
	if n := len([]rune(*v.Doing)); n != MaxDoingRunes {
		t.Fatalf("doing %d runes", n)
	}
	if n := len([]rune(v.Last.Text)); n != MaxLastRunes {
		t.Fatalf("last %d runes", n)
	}
	for _, s := range []string{*v.Doing, v.Last.Text} {
		if strings.ContainsRune(s, '�') {
			t.Fatal("cut inside a rune")
		}
	}
}

func TestAgentStatusDoingIsEscapedForDisplay(t *testing.T) {
	e := newStatusEnv(t)
	e.report(StatusReport{Agent: "alice", State: StateWorking, Doing: sp("a\u202eb\nc")})
	if d := *e.must("alice").Doing; strings.ContainsAny(d, "\u202e\n") {
		t.Fatalf("not escaped: %q", d)
	}
}

func TestAgentStatusLastIsServedOnlyForPreviews(t *testing.T) {
	e := newStatusEnv(t)
	e.report(StatusReport{Agent: "alice", State: StateIdle, Last: sp("secret")})
	if v := e.s.AgentStatuses(false)[0]; v.Last != nil {
		t.Fatal("last served without previews")
	}
	if v := e.s.AgentStatuses(true)[0]; v.Last == nil || v.Last.Text != "secret" {
		t.Fatal("last missing with previews")
	}
}

func TestAgentStatusConcurrentReportsAreRaceFree(t *testing.T) {
	e := newStatusEnv(t)
	for i := 0; i < 4; i++ {
		e.agent(fmt.Sprintf("bob%d", i))
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for n := 0; n < 50; n++ {
				e.report(StatusReport{Agent: fmt.Sprintf("bob%d", i%4), Session: fmt.Sprint(n % 3), State: StateWorking,
					Context: &ContextReport{Used: ip(int64(n))}, Usage: &UsageReport{Input: ip(1)}})
				e.s.AgentStatuses(true)
			}
		}(i)
	}
	wg.Wait()
}

func TestAgentStatusAMetricOnlyFirstReportLeavesStateAtNull(t *testing.T) {
	e := newStatusEnv(t)
	e.report(StatusReport{Agent: "alice", Context: &ContextReport{Used: ip(3)}})
	v := e.must("alice")
	if v.State != StateUnknown || v.StateAt != nil || v.SeenAt == 0 {
		t.Fatalf("%+v", v)
	}
	b, _ := json.Marshal(v)
	if !strings.Contains(string(b), `"state_at":null`) {
		t.Fatalf("%s", b)
	}
}

func TestAgentStatusADelayedReportFromASupersededSessionIsDropped(t *testing.T) {
	e := newStatusEnv(t)
	e.report(StatusReport{Agent: "alice", Session: "A", State: StateWorking})
	e.report(StatusReport{Agent: "alice", Session: "B", State: StateWorking, Context: &ContextReport{Used: ip(5)}})
	e.report(StatusReport{Agent: "alice", Session: "A", State: StateEnded, Context: &ContextReport{Used: ip(99)}})
	v := e.must("alice")
	if v.State != StateWorking || *v.Context.Used != 5 {
		t.Fatalf("a late report from session A changed B: %+v", v)
	}
}

func TestAgentStatusOnlyTheLastFewSupersededSessionsAreRemembered(t *testing.T) {
	e := newStatusEnv(t)
	for i := 0; i < SupersededKept+3; i++ {
		e.report(StatusReport{Agent: "alice", Session: fmt.Sprint("s", i), State: StateIdle})
	}
	if n := len(e.b().by["alice"].superseded); n != SupersededKept {
		t.Fatalf("remembers %d", n)
	}
}

func (e *statusEnv) b() *AgentBoard { return e.s.board }

func TestAgentStatusTheFirstNamedSessionAfterSessionlessReportsResetsTheSessionFields(t *testing.T) {
	e := newStatusEnv(t)
	e.report(StatusReport{Agent: "alice", State: StateWorking, Doing: sp("x"), Context: &ContextReport{Used: ip(1)}, Last: sp("old")})
	e.report(StatusReport{Agent: "alice", Session: "s1", State: StateWorking})
	if v := e.must("alice"); v.Doing != nil || v.Context != nil || v.Last != nil {
		t.Fatalf("not reset: %+v", v)
	}
}

func TestAgentStatusTheBoardSurvivesANewSurface(t *testing.T) {
	e := newStatusEnv(t)
	board := e.s.board
	e.report(StatusReport{Agent: "alice", State: StateWaiting})
	// the daemon opens a new Surface for a networking change, over the same board
	m := NewMachine(e.st, e.key, MachineOpts{Now: e.now})
	r, err := OpenRooms(context.Background(), m)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := OpenSurface(context.Background(), m, r, SurfaceOpts{Name: "solo", AgentStatus: board})
	if err != nil {
		t.Fatal(err)
	}
	if got := s2.AgentStatuses(false); len(got) != 1 || got[0].State != StateWaiting {
		t.Fatalf("%+v", got)
	}
}

func TestAgentStatusEntriesAndTheFullPreviewListStayBounded(t *testing.T) {
	e := newStatusEnv(t)
	big := strings.Repeat("\u202e", MaxLastRunes*2) // escapes to the longest text per rune
	sess := strings.Repeat("s", 200_000)
	for i := 0; i < MaxStatusEntries+40; i++ {
		l := fmt.Sprint("a", i)
		e.agent(l)
		e.advance(time.Second)
		e.report(StatusReport{Agent: l, Session: sess, State: StateIdle, Last: &big, Doing: &big, Model: &big})
	}
	got := e.s.AgentStatuses(true)
	if len(got) != MaxStatusEntries {
		t.Fatalf("%d entries", len(got))
	}
	if _, ok := e.get("a0"); ok {
		t.Fatal("the oldest was kept")
	}
	if _, ok := e.get(fmt.Sprint("a", MaxStatusEntries+39)); !ok {
		t.Fatal("the newest was dropped")
	}
	b, _ := json.Marshal(got)
	if len(b) > 8<<20 {
		t.Fatalf("the full preview list is %d bytes", len(b))
	}
}
