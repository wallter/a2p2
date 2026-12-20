package node_test

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestABareLabelInTheLocalRoomMeansThisMachinesAgentNotYetRegistered(t *testing.T) {
	t.Parallel()
	p := surfacetest.NewPair(t)
	ctx := t.Context()
	me, err := p.Far.S.Register(ctx, "test", "me", "/w/me")
	if err != nil {
		t.Fatal(err)
	}
	s, err := p.Far.S.Send(ctx, node.SendInput{Agent: me.ID, Room: node.LocalLabel, Text: "hi", To: []string{"neon"}})
	if err != nil {
		t.Fatalf("send to neon in local: %v", err)
	}
	if len(s.To) != 1 || s.To[0].Node != p.Far.ID || s.To[0].Agent != "neon" || len(s.NotRegistered) != 1 {
		t.Fatalf("to %+v, not registered %+v", s.To, s.NotRegistered)
	}
}

func TestTheSameLocalAgentWrittenBothWaysCountsOnce(t *testing.T) {
	t.Parallel()
	p := surfacetest.NewPair(t)
	ctx := t.Context()
	me, err := p.Far.S.Register(ctx, "test", "me", "/w/me")
	if err != nil {
		t.Fatal(err)
	}
	s, err := p.Far.S.Send(ctx, node.SendInput{Agent: me.ID, Room: node.LocalLabel, Text: "hi", To: []string{"neon", "neon@" + p.Far.ID}})
	if err != nil || len(s.To) != 1 {
		t.Fatalf("to %+v: %v", s.To, err)
	}
}

func TestASharedRoomWithOnlyThisMachineStillRefusesAnUnknownBareLabel(t *testing.T) {
	t.Parallel()
	p := surfacetest.NewPair(t)
	ctx := t.Context()
	me, err := p.Far.S.Register(ctx, "test", "me", "/w/me")
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Far.S.CreateRoom(ctx, "solo")
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Far.S.Send(ctx, node.SendInput{Agent: me.ID, Room: r.ID, Text: "hi", To: []string{"neon"}})
	if err == nil || !strings.Contains(err.Error(), `no agent "neon" is known`) {
		t.Fatalf("send to neon in a one-member shared room: %v", err)
	}
}

func TestLabelsThatRegisterUnderAnotherFormKeepTheirResolutionInTheLocalRoom(t *testing.T) {
	t.Parallel()
	p := surfacetest.NewPair(t)
	ctx := t.Context()
	me, err := p.Far.S.Register(ctx, "test", "me", "/w/me")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []string{strings.Repeat("a", 60), strings.Repeat("b", 64)} {
		if !core.ValidLabel(l) || core.CleanLabel(l) == l {
			t.Fatalf("%q: not a label that registers under another form", l)
		}
		_, err := p.Far.S.Send(ctx, node.SendInput{Agent: me.ID, Room: node.LocalLabel, Text: "hi", To: []string{l}})
		if err == nil || !strings.Contains(err.Error(), "no agent") {
			t.Fatalf("send to %q: %v", l, err)
		}
	}
}
