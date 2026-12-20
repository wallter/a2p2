package node

import (
	"context"
	"slices"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

func TestSendToALabelNeverSeenOnItsMachineWarnsAndStillSends(t *testing.T) {
	t.Parallel()
	a, b, s, room, agent, _ := quietRig(t)
	to := func(label string) SendInput {
		return SendInput{Agent: agent, Room: room, Text: "brief", To: []string{label + "@" + short(a.id)}}
	}
	sent, err := s.Send(context.Background(), to("w1"))
	want := []core.Addressee{{Node: a.id, Agent: "w1"}}
	if err != nil || sent.ID == "" || !slices.Equal(sent.NotSeen, want) {
		t.Fatalf("never seen: %+v %v", sent, err)
	}
	a.register("w1")
	a.send(room, "w1", "hello")
	b.mustPull(room, a, PullOpts{})
	sent, err = s.Send(context.Background(), to("w1"))
	if err != nil || sent.ID == "" || len(sent.NotSeen) != 0 {
		t.Fatalf("after it wrote in the room: %+v %v", sent, err)
	}
	if sent, err = s.Send(context.Background(), SendInput{Agent: agent, Room: room, Text: "brief", To: []string{"human@" + short(a.id)}}); err != nil || len(sent.NotSeen) != 0 {
		t.Fatalf("the person is never unknown: %+v %v", sent.NotSeen, err)
	}
}
