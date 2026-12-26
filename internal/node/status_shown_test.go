package node

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// listed is what a short status lists, sorted, and how many it leaves out.
func (e *surfEnv) listed() ([]string, int) {
	e.t.Helper()
	st, err := e.s.Status(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	shown, levels, omitted := ShortList(st.Agents, st.Levels, e.now())
	var out []string
	ids := map[string]bool{}
	for _, a := range shown {
		out = append(out, a.Label)
		ids[a.ID] = true
	}
	for _, l := range levels {
		if !ids[l.Agent] {
			e.t.Errorf("a level of an agent left out: %+v", l)
		}
	}
	slices.Sort(out)
	return out, omitted
}

func TestAShortStatusListsTheActiveAgentsAndThePerson(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	clock := time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)
	e.now = func() time.Time { return clock }
	e.restart()
	e.agent("gone")
	clock = clock.Add(IdleAfter + time.Hour)
	alice := e.agent("alice")

	if got, omitted := e.listed(); !slices.Equal(got, []string{"alice", "human"}) || omitted != 1 {
		t.Fatalf("after days away: %v, %d left out", got, omitted)
	}
	// A hidden name resolves when addressed; unread mail does not list it.
	e.send(SendInput{Agent: alice, Text: "for you", To: []string{"gone"}})
	if got, omitted := e.listed(); !slices.Equal(got, []string{"alice", "human"}) || omitted != 1 {
		t.Fatalf("with unread mail: %v, %d left out", got, omitted)
	}
	// The page's writers have it, so that its name can be typed.
	ws, err := e.s.PageWriters(context.Background(), "local")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(ws, func(w WriterView) bool { return w.Agent == "gone@"+e.s.m.ID && w.Inactive }) {
		t.Fatalf("writers lack the hidden agent: %+v", ws)
	}
	// It is listed again once it is back, and its mail is there.
	gone := e.agent("gone")
	if got, omitted := e.listed(); !slices.Equal(got, []string{"alice", "gone", "human"}) || omitted != 0 {
		t.Fatalf("after it came back: %v, %d left out", got, omitted)
	}
	in, err := e.s.Inbox(context.Background(), gone, "", InboxOpts{})
	if err != nil || len(in.Entries) != 1 {
		t.Fatalf("inbox: %v %+v", err, in.Entries)
	}
}

func TestARegistrationDoesNotKeepAnAgentThatMakesNoCallsListed(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 4, 9, 9, 0, 0, 0, time.UTC)
	old := now.Add(-IdleAfter - time.Hour)
	shown, _, omitted := ShortList([]store.Agent{
		{ID: "a", Label: "registers", LastSeen: now, LastActive: old},
		{ID: "b", Label: "new", LastSeen: now},
	}, nil, now)
	if len(shown) != 1 || shown[0].Label != "new" || omitted != 1 {
		t.Fatalf("listed %+v, %d left out", shown, omitted)
	}
}

func TestAStreamWaitingForTextAndAGapCountsOnce(t *testing.T) {
	t.Parallel()
	ws := []Wait{
		{Room: "r1", Author: "a", Epoch: "e", Reason: WaitText},
		{Room: "r1", Author: "a", Epoch: "e", Reason: "gap"},
		{Room: "r1", Author: "b", Epoch: "e", Reason: "gap"},
		{Room: "r2", Author: "a", Epoch: "e", Reason: "gap"},
	}
	if n := Streams(ws); n != 3 {
		t.Fatalf("%d streams, want 3", n)
	}
}

func TestStatusWritersOfCurrentMembersSurviveRemovedMachinesFlood(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	b.pin(room, a)
	b.pull(room, a)

	a.register("alice")
	a.send(room, "alice", "hello")

	for i := 0; i < maxWriters+1; i++ {
		label := fmt.Sprintf("bot%02d", i)
		b.register(label)
		b.send(room, label, "noise")
	}
	for _, rec := range b.records(room) {
		a.take(rec)
	}

	a.change(room, Change{Kind: core.EntryRemove, Target: b.id})
	s, err := OpenSurface(context.Background(), a.m, a.r, SurfaceOpts{Name: "a", Book: addrbook.NewBook()})
	if err != nil {
		t.Fatal(err)
	}
	sv, err := s.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ms := a.state(room).Members; len(ms) != 1 || ms[0] != a.id {
		t.Fatalf("members after the removal = %v, want a alone", ms)
	}
	ws := sv.Writers[room]
	if len(ws) != 1 || ws[0].Node != a.id || !strings.Contains(ws[0].Agent, "alice") {
		t.Fatalf("writers of the room after b's removal = %+v, want a's agent alice, the only current member seen writing", ws)
	}
}
