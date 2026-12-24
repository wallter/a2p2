package node

import (
	"context"
	"testing"
)

func TestWaitBoardSurvivesANewSurface(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	b := NewAgentBoard()
	done := b.begin("alice", ListenOpts{Kind: ListenWait}, waitScope{kind: waitUnfiltered})
	s2, err := OpenSurface(context.Background(), e.s.m, e.s.r, SurfaceOpts{Name: "solo", AgentStatus: b})
	if err != nil {
		t.Fatal(err)
	}
	if !s2.Listening("alice") {
		t.Fatal("open wait lost across new Surface")
	}
	done(EndedClosed)
	if s2.Listening("alice") {
		t.Fatal("closed wait still marked listening")
	}
}
