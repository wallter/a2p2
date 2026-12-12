package node

// D96: a send says which addressees' machines have been silent, and the
// listings for agents leave out this machine's long-finished labels.

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// quietRig is two members over the real pull exchange: b has a surface and
// has pulled from a once.
func quietRig(t *testing.T) (a, b *pnode, s *Surface, room, agent string, clock *time.Time) {
	t.Helper()
	clock = lclock()
	net := newMemNet()
	a, b = newPNode(t, net, "a", newLNode(t, "a", clock)), newPNode(t, net, "b", newLNode(t, "b", clock))
	room = a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	b.pin(room, a.lnode)
	b.mustPull(room, a, PullOpts{})
	s, err := OpenSurface(context.Background(), b.m, b.r, SurfaceOpts{Name: "bee"})
	if err != nil {
		t.Fatal(err)
	}
	ag, err := s.Register(context.Background(), "claude", "lead", "")
	if err != nil {
		t.Fatal(err)
	}
	return a, b, s, room, ag.ID, clock
}

// [A1, D96] A lead sends to an agent whose machine went to sleep. The send
// succeeds and names the machine, once for two of its agents, with when it
// was last heard from; nothing is said at or before QuietAfter, of this
// machine's own agents, or of a room-wide message.
func TestSendNamesTheAddresseesMachineThatHasBeenSilentSinceItsLastPull(t *testing.T) {
	a, b, s, room, agent, clock := quietRig(t)
	heard := *clock
	w1, w2 := "w1@"+short(a.id), "w2@"+short(a.id)
	send := func(to ...string) []QuietMachine {
		t.Helper()
		sent, err := s.Send(context.Background(), SendInput{Agent: agent, Room: room, Text: "brief", To: to})
		if err != nil || sent.ID == "" {
			t.Fatalf("send: %+v %v", sent, err)
		}
		return sent.Quiet
	}
	*clock = heard.Add(QuietAfter)
	if q := send(w1); len(q) != 0 {
		t.Fatalf("at the limit: %+v", q)
	}
	*clock = heard.Add(QuietAfter + time.Minute)
	if q := send(w1, "x@"+short(b.id), w2); len(q) != 1 || q[0].Node != a.id || !q[0].LastHeard.Equal(heard) {
		t.Fatalf("past the limit: %+v, want %s once, last heard %v", q, short(a.id), heard)
	}
	if q := send("x@" + short(b.id)); len(q) != 0 {
		t.Fatalf("this machine named as quiet: %+v", q)
	}
	if q := send(); len(q) != 0 {
		t.Fatalf("a room-wide message: %+v", q)
	}
}

// [D96] A member that is up but has nothing new is not quiet: a pull that
// brings nothing counts as hearing from it, and so does a pull it makes
// from here, which is all an outbound-only member ever does.
func TestAnIdleMemberThatIsUpIsNeverCalledQuiet(t *testing.T) {
	for _, tc := range []struct {
		name  string
		touch func(a, b *pnode, room string)
	}{
		{"this machine pulls", func(a, b *pnode, room string) { b.mustPull(room, a, PullOpts{}) }},
		{"the member pulls from here", func(a, b *pnode, room string) { a.mustPull(room, b, PullOpts{}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b, s, room, agent, clock := quietRig(t)
			*clock = clock.Add(3 * QuietAfter)
			tc.touch(a, b, room)
			*clock = clock.Add(QuietAfter / 2)
			sent, err := s.Send(context.Background(), SendInput{Agent: agent, Room: room, Text: "brief", To: []string{"w1@" + short(a.id)}})
			if err != nil || len(sent.Quiet) != 0 {
				t.Fatalf("quiet %+v %v", sent.Quiet, err)
			}
		})
	}
}

// [D96] A member this machine has never heard from is named, with no time.
func TestSendToAMachineNeverHeardFromSaysSo(t *testing.T) {
	other, _, s, room, agent := sharedRoom(t, "ops")
	sent, err := s.Send(context.Background(), SendInput{Agent: agent, Room: room, Text: "brief", To: []string{"w1@" + short(other.id)}})
	if err != nil || len(sent.Quiet) != 1 || sent.Quiet[0].Node != other.id || !sent.Quiet[0].LastHeard.IsZero() {
		t.Fatalf("quiet %+v %v", sent.Quiet, err)
	}
}

// [A2, D96] A machine that ran many short-lived workers lists those seen
// lately, newest first, and counts every other.
func TestRecentAgentsLeavesOutFinishedWorkersAndCountsThem(t *testing.T) {
	now := *lclock()
	var all []store.Agent
	for i := range 5 {
		all = append(all, store.Agent{ID: fmt.Sprintf("old%d", i), LastSeen: now.Add(-AgentRecentFor - time.Duration(i+1)*time.Minute)})
	}
	all = append(all, store.Agent{ID: "edge", LastSeen: now.Add(-AgentRecentFor)},
		store.Agent{ID: "me", LastSeen: now}, store.Agent{ID: "hour", LastSeen: now.Add(-time.Hour)})
	for _, tc := range []struct{ limit, want, omitted int }{{25, 3, 5}, {2, 2, 6}, {0, 0, 8}} {
		got, omitted := RecentAgents(all, now, tc.limit)
		if len(got) != tc.want || omitted != tc.omitted {
			t.Fatalf("limit %d: %d listed, %d omitted", tc.limit, len(got), omitted)
		}
		for i, id := range []string{"me", "hour", "edge"}[:tc.want] {
			if got[i].ID != id {
				t.Fatalf("limit %d: %+v", tc.limit, got)
			}
		}
	}
	if all[0].ID != "old0" || all[6].ID != "me" {
		t.Fatal("the caller's list was reordered")
	}
}

// [D96] The time is the newest over every room: a machine heard from in
// another room is not quiet, whatever the room of the send last saw.
func TestAMachineHeardFromInAnotherRoomIsNotQuiet(t *testing.T) {
	a, b, s, room, agent, clock := quietRig(t)
	other := a.create("other")
	a.change(other, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	b.pin(other, a.lnode)
	*clock = clock.Add(3 * QuietAfter)
	b.mustPull(other, a, PullOpts{})
	sent, err := s.Send(context.Background(), SendInput{Agent: agent, Room: room, Text: "brief", To: []string{"w1@" + short(a.id)}})
	if err != nil || len(sent.Quiet) != 0 {
		t.Fatalf("quiet %+v %v", sent.Quiet, err)
	}
}

// [D96] A machine that is no longer a member is not said to be quiet: the
// message does not wait for it.
func TestAMachineRemovedFromTheRoomIsNotCalledQuiet(t *testing.T) {
	other, _, s, room, _ := sharedRoom(t, "ops")
	to := []core.Addressee{{Agent: "w1", Node: other.id}}
	if q := s.quietMachines(context.Background(), room, to); len(q) != 1 {
		t.Fatalf("a member never heard from: %+v", q)
	}
	st, err := s.r.State(room)
	if err != nil {
		t.Fatal(err)
	}
	st.Members = slices.DeleteFunc(slices.Clone(st.Members), func(n string) bool { return n == other.id })
	s.r.setState(room, &st)
	if q := s.quietMachines(context.Background(), room, to); len(q) != 0 {
		t.Fatalf("a removed machine: %+v", q)
	}
}
