package node

import (
	"strconv"
	"testing"
)

func TestOnlyARequestInItsOwnNameMakesAnAgentAUser(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	reader := e.agent("reader")
	if e.s.UsesA2P2(t.Context(), "reader") {
		t.Fatal("registering counted as use")
	}
	e.s.MarkActive(reader)
	if !e.s.UsesA2P2(t.Context(), "reader") || e.s.UsesA2P2(t.Context(), "other") {
		t.Fatal("the request did not count, or counted for another label")
	}
	for i := range 3 * maxActiveMarks {
		e.s.MarkActive(e.s.agentID("made-up-"+strconv.Itoa(i), e.s.m.ID))
	}
	e.s.act.mu.Lock() // the writer of the marks still runs
	defer e.s.act.mu.Unlock()
	if n := len(e.s.act.marks); n > maxActiveMarks {
		t.Fatalf("%d labels kept", n)
	}
}
