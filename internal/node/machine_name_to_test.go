package node_test

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestAMachineNameAfterTheAtIsRefusedWithTheRoomsMachinesByNameAndID(t *testing.T) {
	t.Parallel()
	p := surfacetest.NewPair(t)
	ctx := t.Context()
	short := func(id string) string { return id[:8] }
	for to, want := range map[string]string{"bot@m8": "write bot@" + short(p.Here.ID), "lead@m7": "write lead@" + short(p.Far.ID)} {
		_, err := p.Here.S.Send(ctx, node.SendInput{Agent: p.Here.S.HumanID(), Room: p.Room, Text: "hi", To: []string{to}})
		if err == nil || !strings.Contains(err.Error(), "names no machine") || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), " in room ") {
			t.Fatalf("to %s: %v", to, err)
		}
		// From the local room the hint names the room that holds the machine.
		_, err = p.Here.S.Send(ctx, node.SendInput{Agent: p.Here.S.HumanID(), Room: p.Here.S.LocalRoom(), Text: "hi", To: []string{to}})
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), " in room ") {
			t.Fatalf("to %s from the local room: %v", to, err)
		}
	}
	for _, to := range []string{"lead@nosuch", "lead@" + strings.Repeat("ab", 32)} {
		_, err := p.Here.S.Send(ctx, node.SendInput{Agent: p.Here.S.HumanID(), Room: p.Room, Text: "hi", To: []string{to}})
		if err == nil || !strings.Contains(err.Error(), "names no machine") ||
			!strings.Contains(err.Error(), "m7 ("+short(p.Far.ID)) || !strings.Contains(err.Error(), "m8 ("+short(p.Here.ID)) {
			t.Fatalf("to %s: %v", to, err)
		}
	}
	for _, id := range []string{p.Far.ID, short(p.Far.ID)} {
		if s, err := p.Here.S.Send(ctx, node.SendInput{Agent: p.Here.S.HumanID(), Room: p.Room, Text: "hi", To: []string{"lead@" + id}}); err != nil || len(s.To) != 1 || s.To[0].Node != p.Far.ID {
			t.Fatalf("to lead@%s: %+v %v", id, s.To, err)
		}
	}
}
