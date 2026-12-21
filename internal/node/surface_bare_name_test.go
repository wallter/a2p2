package node

import (
	"context"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

type bareSetup struct {
	a, b       *fnode
	s, far     *Surface
	alice, bob string
	room       string
}

func newBareSetup(t *testing.T) *bareSetup {
	t.Helper()
	ctx := context.Background()
	ns := filesNet(t, "a", "b")
	x := &bareSetup{a: ns[0], b: ns[1]}
	var err error
	if x.s, err = OpenSurface(ctx, x.a.m, x.a.r, SurfaceOpts{Name: "a"}); err != nil {
		t.Fatal(err)
	}
	if x.far, err = OpenSurface(ctx, x.b.m, x.b.r, SurfaceOpts{Name: "b"}); err != nil {
		t.Fatal(err)
	}
	alice, err := x.s.Register(ctx, "test", "alice", "/w/alice")
	if err != nil {
		t.Fatal(err)
	}
	x.alice = alice.ID
	x.room = fileRoom(t, x.a, x.b)
	return x
}

func TestARefusalForAMachineInTwoRoomsAsksForTheRoom(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	x := newBareSetup(t)
	x.farPosts(t, "planner")
	ops := x.a.create("ops")
	if got := x.a.change(ops, Change{Kind: core.EntryAdd, Target: x.b.id, Name: "b", History: true}); got.Effect != EffectApplied {
		t.Fatalf("add b: %+v", got)
	}
	_, err := x.s.Send(ctx, SendInput{Agent: x.alice, Text: "hi", To: []string{"planner"}})
	if err == nil || !strings.Contains(err.Error(), "Send to that id with --room ROOM, or add --room local") {
		t.Fatalf("refusal: %v", err)
	}
}

func TestARefusalNamesEveryMachineThatHoldsTheName(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ns := filesNet(t, "a", "b", "c")
	a, b, c := ns[0], ns[1], ns[2]
	room := fileRoom(t, a, b, c)
	s, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	alice, err := s.Register(ctx, "test", "alice", "/w/alice")
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []*fnode{b, c} {
		o.pull(room, a.lnode)
		o.register("planner")
		o.send(room, "planner", "here")
		for _, r := range o.records(room) {
			a.take(r)
		}
	}
	_, err = s.Send(ctx, SendInput{Agent: alice.ID, Text: "hi", To: []string{"planner"}})
	for _, o := range []*fnode{b, c} {
		if err == nil || !strings.Contains(err.Error(), "planner@"+short(o.id)+" is in room team") {
			t.Fatalf("refusal: %v", err)
		}
	}
}

func TestAShortPrefixOfTwoMachinesNamesNeither(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := lclock()
	host := newLNode(t, "host", clock)
	t1 := newLNodeAs(t, "t1", twinA, clock)
	t2 := newLNodeAs(t, "t2", twinB, clock)
	room := host.create("twins")
	for _, n := range []*lnode{t1, t2} {
		if got := host.change(room, Change{Kind: core.EntryAdd, Target: n.id, Name: n.name, History: true}); got.Effect != EffectApplied {
			t.Fatalf("add %s: %+v", n.name, got)
		}
	}
	s, err := OpenSurface(ctx, host.m, host.r, SurfaceOpts{Name: "host"})
	if err != nil {
		t.Fatal(err)
	}
	me, err := s.Register(ctx, "test", "me", "/w/me")
	if err != nil {
		t.Fatal(err)
	}
	given := "bob@" + t1.id[:4]
	want := `"` + given + `": give at least 8 characters of the machine id (a2p2 status lists machines)`
	if _, err := s.Send(ctx, SendInput{Agent: me.ID, Text: "hi", To: []string{given}}); err == nil || err.Error() != want {
		t.Fatalf("two matches: %v", err)
	}
}

func (x *bareSetup) farPosts(t *testing.T, label string) {
	t.Helper()
	ctx := context.Background()
	ag, err := x.far.Register(ctx, "test", label, "/w/"+label)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.far.Send(ctx, SendInput{Agent: ag.ID, Room: x.room, Text: "here"}); err != nil {
		t.Fatal(err)
	}
	x.a.pullAll(x.room, x.b)
}

func (x *bareSetup) localRecords(t *testing.T) int {
	t.Helper()
	es, err := x.s.History(context.Background(), "", x.s.LocalRoom(), "", 50)
	if err != nil {
		t.Fatal(err)
	}
	return len(es)
}

func (x *bareSetup) refusal(name string) string {
	return `no agent "` + name + `" is registered on this machine; ` + name + "@" + short(x.b.id) + " is in room team. " +
		"Send to that id, or add --room local to leave the message here for a future " + name
}

func TestABareNameKnownOnlyOnAnotherMachineIsRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	x := newBareSetup(t)
	x.farPosts(t, "planner")

	_, err := x.s.Send(ctx, SendInput{Agent: x.alice, Text: "review this", To: []string{"planner"}})
	if err == nil || err.Error() != x.refusal("planner") {
		t.Fatalf("bare send: %v", err)
	}
	if n := x.localRecords(t); n != 0 {
		t.Fatalf("local room has %d records after a refusal", n)
	}

	held, err := x.s.Send(ctx, SendInput{Agent: x.alice, Room: LocalLabel, Text: "review this", To: []string{"planner"}})
	if err != nil || held.Room != x.s.LocalRoom() || len(held.NotRegistered) != 1 {
		t.Fatalf("--room local: %+v %v", held, err)
	}
}

func TestOneBareNameKnownElsewhereRefusesTheWholeSend(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	x := newBareSetup(t)
	x.farPosts(t, "planner")

	for _, to := range [][]string{{"alice", "planner"}, {"planner", "alice"}, {"planner", "carol@" + x.a.id[:8]}} {
		_, err := x.s.Send(ctx, SendInput{Agent: x.alice, Text: "both", To: to})
		if err == nil || err.Error() != x.refusal("planner") {
			t.Fatalf("send to %v: %v", to, err)
		}
	}
	if n := x.localRecords(t); n != 0 {
		t.Fatalf("local room has %d records after a refusal", n)
	}
}

func TestAFileSendToABareNameKnownElsewhereIsRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	x := newBareSetup(t)
	x.farPosts(t, "planner")

	src := writeSource(t, "note.txt", "hello")
	_, err := x.s.SendFiles(ctx, SendInput{Agent: x.alice, Text: "see file", To: []string{"planner"}}, []string{src})
	if err == nil || err.Error() != x.refusal("planner") {
		t.Fatalf("bare file send: %v", err)
	}
	if n := x.localRecords(t); n != 0 {
		t.Fatalf("local room has %d records after a refusal", n)
	}
}

func TestARefusedBareNameListsEveryMachineAndRoom(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	x := newBareSetup(t)
	x.farPosts(t, "planner")
	x.farPosts(t, "scout")
	ops := x.a.create("ops")
	if got := x.a.change(ops, Change{Kind: core.EntryAdd, Target: x.b.id, Name: "b", History: true}); got.Effect != EffectApplied {
		t.Fatalf("add b: %+v", got)
	}
	x.b.pin(ops, x.a.lnode)
	x.b.pull(ops, x.a.lnode)
	ag, err := x.far.Register(ctx, "test", "planner", "/w/planner")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.far.Send(ctx, SendInput{Agent: ag.ID, Room: ops, Text: "here too"}); err != nil {
		t.Fatal(err)
	}
	x.a.pullAll(ops, x.b)

	_, err = x.s.Send(ctx, SendInput{Agent: x.alice, Text: "both", To: []string{"planner", "scout"}})
	if err == nil {
		t.Fatal("not refused")
	}
	id := "@" + short(x.b.id)
	for _, want := range []string{"planner" + id + " is in rooms ", "team", "ops", "scout" + id + " is in room team",
		"Send to the ids you mean with --room ROOM, or add --room local to leave the message here for a future planner or scout"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("missing %q in %v", want, err)
		}
	}
}

func TestABareNameStaysHereWhenNoOtherMachineHoldsIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	held := func(t *testing.T, x *bareSetup, name string) {
		t.Helper()
		sent, err := x.s.Send(ctx, SendInput{Agent: x.alice, Text: "hi", To: []string{name}})
		if err != nil || sent.Room != x.s.LocalRoom() || len(sent.To) != 1 || sent.To[0].Node != x.a.id {
			t.Fatalf("send to %s: %+v %v", name, sent, err)
		}
	}
	t.Run("unknown name", func(t *testing.T) {
		x := newBareSetup(t)
		x.farPosts(t, "planner")
		held(t, x, "nobody")
	})
	t.Run("registered here too", func(t *testing.T) {
		x := newBareSetup(t)
		x.farPosts(t, "planner")
		if _, err := x.s.Register(ctx, "test", "planner", "/w/planner"); err != nil {
			t.Fatal(err)
		}
		held(t, x, "planner")
	})
	t.Run("former member", func(t *testing.T) {
		x := newBareSetup(t)
		x.farPosts(t, "planner")
		if got := x.a.change(x.room, Change{Kind: core.EntryRemove, Target: x.b.id}); got.Effect != EffectApplied {
			t.Fatalf("remove b: %+v", got)
		}
		held(t, x, "planner")
	})
	t.Run("room set aside", func(t *testing.T) {
		x := newBareSetup(t)
		x.farPosts(t, "planner")
		x.a.r.quarantine(x.room, "team", "test")
		held(t, x, "planner")
		given := "reviewer@" + x.b.id[:4]
		if _, err := x.s.Send(ctx, SendInput{Agent: x.alice, Text: "hi", To: []string{given}}); err == nil ||
			strings.Contains(err.Error(), "the one match") {
			t.Fatalf("a machine of a room set aside was named: %v", err)
		}
	})
	t.Run("keyed retry", func(t *testing.T) {
		x := newBareSetup(t)
		in := SendInput{Agent: x.alice, Text: "once", To: []string{"planner"}, ClientRef: "retry-1"}
		first, err := x.s.Send(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		x.farPosts(t, "planner")
		again, err := x.s.Send(ctx, in)
		if err != nil || !again.Already || again.ID != first.ID {
			t.Fatalf("retry: %+v %v", again, err)
		}
	})
}

func TestAShortMachinePrefixNamesTheMinimum(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	x := newBareSetup(t)
	given := "reviewer@" + x.b.id[:4]
	want := `"` + given + `": give at least 8 characters of the machine id; the one match is reviewer@` + short(x.b.id)
	for _, room := range []string{"", "team"} {
		if _, err := x.s.Send(ctx, SendInput{Agent: x.alice, Room: room, Text: "hi", To: []string{given}}); err == nil || err.Error() != want {
			t.Fatalf("room %q: %v", room, err)
		}
	}
	none := "reviewer@000000"
	want = `"` + none + `": give at least 8 characters of the machine id (a2p2 status lists machines)`
	if _, err := x.s.Send(ctx, SendInput{Agent: x.alice, Text: "hi", To: []string{none}}); err == nil || err.Error() != want {
		t.Fatalf("no match: %v", err)
	}
	if n := x.localRecords(t); n != 0 {
		t.Fatalf("local room has %d records", n)
	}
}
