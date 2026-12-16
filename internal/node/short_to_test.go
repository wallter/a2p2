package node_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

// A name without its machine reaches the one agent of that name the room
// knows, here or on another member's machine (D108). With two the sender is
// told both ids, and nothing is sent.
func TestANameWithoutItsMachineReachesTheOneAgentThatHasIt(t *testing.T) {
	p := surfacetest.NewPair(t)
	ctx := t.Context()
	agent := func(m *surfacetest.Machine, label string) string {
		t.Helper()
		a, err := m.S.Register(ctx, "test", label, "/w/"+label)
		if err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	me, far := agent(p.Here, "me"), agent(p.Far, "lead")
	send := func(to string) (node.Sent, error) {
		return p.Here.S.Send(ctx, node.SendInput{Agent: me, Room: p.Room, Text: "hi", To: []string{to}})
	}
	if _, err := send("lead"); err == nil || !strings.Contains(err.Error(), "no agent") {
		t.Fatalf("before lead wrote here: %v", err)
	}
	if _, err := p.Far.S.Send(ctx, node.SendInput{Agent: far, Room: p.Room, Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	p.Deliver(t)
	if s, err := send("lead"); err != nil || len(s.To) != 1 || s.To[0].Node != p.Far.ID || s.To[0].Agent != "lead" {
		t.Fatalf("to the other machine's lead: %+v %v", s.To, err)
	}
	here := agent(p.Here, "lead")
	if _, err := send("lead"); err == nil || !strings.Contains(err.Error(), here) || !strings.Contains(err.Error(), far) {
		t.Fatalf("with two leads: %v", err)
	}
	var many []string
	for i := range core.MaxTo + 1 {
		many = append(many, fmt.Sprintf("a%d@%s", i, p.Far.ID))
	}
	if _, err := p.Here.S.Send(ctx, node.SendInput{Agent: me, Room: p.Room, Text: "hi", To: many}); err == nil || !strings.Contains(err.Error(), "at most 32 agents") || strings.Contains(err.Error(), "everyone") {
		t.Fatalf("more names than a message takes: %v", err)
	}
	if s, err := p.Here.S.Send(ctx, node.SendInput{Agent: me, Room: p.Room, Text: "hi", To: slices.Repeat([]string{far}, 40)}); err != nil || len(s.To) != 1 {
		t.Fatalf("one agent named 40 times: %+v %v", s.To, err)
	}
	// An agent named twice, by its full id and by a shorter one, counts once
	// against the limit.
	full := many[: core.MaxTo-1 : core.MaxTo-1]
	full = append(full, far, "lead@"+p.Far.ID[:8])
	if s, err := p.Here.S.Send(ctx, node.SendInput{Agent: me, Room: p.Room, Text: "hi", To: full}); err != nil || len(s.To) != core.MaxTo {
		t.Fatalf("%d names of %d agents: %d %v", len(full), core.MaxTo, len(s.To), err)
	}
	// In the local room only this machine's agents can be meant.
	if s, err := p.Here.S.Send(ctx, node.SendInput{Agent: me, Text: "hi", To: []string{"lead"}}); err != nil || len(s.To) != 1 || s.To[0].Node != p.Here.ID {
		t.Fatalf("in the local room: %+v %v", s.To, err)
	}
}

// A name reaches its agent however many others wrote after it (D108): the
// lookup is not limited to the newest writers.
func TestANameReachesAnAgentThatManyOthersWroteAfter(t *testing.T) {
	p := surfacetest.NewPair(t)
	ctx := t.Context()
	agent := func(m *surfacetest.Machine, label string) string {
		t.Helper()
		a, err := m.S.Register(ctx, "test", label, "/w/"+label)
		if err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	me := agent(p.Here, "me")
	for _, label := range append([]string{"old"}, func() []string {
		var l []string
		for i := range 70 {
			l = append(l, fmt.Sprintf("w%d", i))
		}
		return l
	}()...) {
		if _, err := p.Far.S.Send(ctx, node.SendInput{Agent: agent(p.Far, label), Room: p.Room, Text: "hello"}); err != nil {
			t.Fatal(err)
		}
	}
	p.Deliver(t)
	if s, err := p.Here.S.Send(ctx, node.SendInput{Agent: me, Room: p.Room, Text: "hi", To: []string{"old"}}); err != nil || len(s.To) != 1 || s.To[0].Agent != "old" {
		t.Fatalf("to old after 70 newer writers: %+v %v", s.To, err)
	}
}
