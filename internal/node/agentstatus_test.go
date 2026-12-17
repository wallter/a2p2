package node

import (
	"context"
	"testing"
	"time"
)

func TestWaitBoardSurvivesANewSurface(t *testing.T) {
	e := newSurf(t)
	b := NewAgentBoard(time.Minute)
	done := b.openWait("alice", waitScope{kind: waitUnfiltered})
	defer done()
	s2, err := OpenSurface(context.Background(), e.s.m, e.s.r, SurfaceOpts{Name: "solo", AgentStatus: b})
	if err != nil {
		t.Fatal(err)
	}
	if !s2.Listening("alice") {
		t.Fatal("open wait lost across new Surface")
	}
	done()
	if s2.Listening("alice") {
		t.Fatal("closed wait still marked listening")
	}
}
