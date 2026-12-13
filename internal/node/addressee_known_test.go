package node_test

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

// A send to a name the room knows no agent of is refused saying when an
// agent becomes known and where the known ones are listed (D109).
func TestSendToANameTheRoomKnowsNoAgentOfSaysWhenAnAgentBecomesKnown(t *testing.T) {
	p := surfacetest.NewPair(t)
	ctx := t.Context()
	me, err := p.Far.S.Register(ctx, "test", "me", "/w/me")
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Far.S.Send(ctx, node.SendInput{Agent: me.ID, Room: p.Room, Text: "hi", To: []string{"ghost"}})
	want := `no agent "ghost" is known in this room yet: one on this machine once it has used a2p2 (an inbox read is enough), one on another once its first message here arrives; or write ghost@MACHINE-ID (a2p2 status lists machines)`
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("send to ghost: %v, want %q", err, want)
	}
}
