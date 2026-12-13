package node_test

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

// The part of an agent id after the @ may be the machine's name, as room
// list and status show it: bot@m8 reaches the agent bot on the machine
// named m8. The name is the one the room's log records (the grant that
// admitted the machine), or — when the room was joined by invite and the
// log names its creator nowhere — the one the preview of the join gave
// (named()). A name no machine of the room carries is refused with the
// machines of the room listed.
func TestAMachineNameAfterTheAtReachesTheMachineItNames(t *testing.T) {
	p := surfacetest.NewPair(t)
	ctx := t.Context()
	// Far's log records Here's name in the grant that admitted it.
	if s, err := p.Far.S.Send(ctx, node.SendInput{Agent: p.Far.S.HumanID(), Room: p.Room, Text: "hi", To: []string{"bot@m8"}}); err != nil || len(s.To) != 1 || s.To[0].Node != p.Here.ID || s.To[0].Agent != "bot" {
		t.Fatalf("to bot@m8 from Far: %+v %v", s.To, err)
	}
	// Here's log names Far nowhere; only the preview of the join does.
	if s, err := p.Here.S.Send(ctx, node.SendInput{Agent: p.Here.S.HumanID(), Room: p.Room, Text: "hi", To: []string{"lead@m7"}}); err != nil || len(s.To) != 1 || s.To[0].Node != p.Far.ID || s.To[0].Agent != "lead" {
		t.Fatalf("to lead@m7 from Here: %+v %v", s.To, err)
	}
	// A name no machine of the room carries is refused, listing them.
	_, err := p.Here.S.Send(ctx, node.SendInput{Agent: p.Here.S.HumanID(), Room: p.Room, Text: "hi", To: []string{"lead@nosuch"}})
	if err == nil || !strings.Contains(err.Error(), "names no machine") || !strings.Contains(err.Error(), "m7") || !strings.Contains(err.Error(), "m8") {
		t.Fatalf("to lead@nosuch: %v", err)
	}
	// The machine's full and short ids still reach it by id, not by name.
	if s, err := p.Here.S.Send(ctx, node.SendInput{Agent: p.Here.S.HumanID(), Room: p.Room, Text: "hi", To: []string{"lead@" + p.Far.ID}}); err != nil || len(s.To) != 1 || s.To[0].Node != p.Far.ID {
		t.Fatalf("to lead@full-id from Here: %+v %v", s.To, err)
	}
}
