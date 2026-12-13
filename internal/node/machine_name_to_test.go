package node_test

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

// A machine chooses its own name, so a name after the @ never routes a
// message (review of D109): bot@m8 is refused, and the refusal lists the
// room's machines by name and id, so the id meant can be copied. An id
// that is no member's, full or short, gets the same list; ids still reach
// their machines.
func TestAMachineNameAfterTheAtIsRefusedWithTheRoomsMachinesByNameAndID(t *testing.T) {
	p := surfacetest.NewPair(t)
	ctx := t.Context()
	short := func(id string) string { return id[:8] }
	for _, to := range []string{"bot@m8", "lead@m7", "lead@nosuch", "lead@" + strings.Repeat("ab", 32)} {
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
