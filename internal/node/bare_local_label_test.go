package node_test

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

// D108: in the local room, which holds only this machine's agents, a plain
// label means this machine's agent, held until it registers.
func TestABareLabelInTheLocalRoomMeansThisMachinesAgentNotYetRegistered(t *testing.T) {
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

// The same agent written both ways in one send counts once.
func TestTheSameLocalAgentWrittenBothWaysCountsOnce(t *testing.T) {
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

// A shared room with one member is not the local room: an unknown bare
// label is still refused there.
func TestASharedRoomWithOnlyThisMachineStillRefusesAnUnknownBareLabel(t *testing.T) {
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

// A label of 57 to 64 bytes registers shortened (core.CleanLabel), so it
// keeps the resolution it had: it is not taken as written.
func TestLabelsThatRegisterUnderAnotherFormKeepTheirResolutionInTheLocalRoom(t *testing.T) {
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
