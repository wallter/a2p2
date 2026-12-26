package node

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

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

// notesOf sends and gives all that the sender is told, in one string.
func notesOf(t *testing.T, s *Surface, in SendInput) string {
	t.Helper()
	sent, err := s.Send(context.Background(), in)
	if err != nil || sent.ID == "" {
		t.Fatalf("send: %+v %v", sent, err)
	}
	return strings.Join(s.SendNotes(context.Background(), in, sent), "|")
}

func TestASendSaysWhichAgentsOfAnotherMachineMayNotReadItSoon(t *testing.T) {
	t.Parallel()
	a, b, s, room, agent, clock := quietRig(t)
	w1, w2, ghost := "w1@"+short(a.id), "w2@"+short(a.id), "ghost@"+short(a.id)
	for _, l := range []string{"w1", "w2"} {
		a.register(l)
		a.send(room, l, "hello")
	}
	b.mustPull(room, a, PullOpts{})
	notes := func(to ...string) string {
		t.Helper()
		return notesOf(t, s, SendInput{Agent: agent, Room: room, Text: "brief", To: to})
	}
	if n := notes(w1, "human@"+short(a.id)); n != "" {
		t.Fatalf("all is well: %q", n)
	}
	if n := notes(w1, ghost); n != "May not read it soon: "+ghost+" (has not written in this room; check the name)." {
		t.Fatalf("a name never seen: %q", n)
	}
	*clock = clock.Add(QuietAfter + time.Minute)
	if n := notes(w1, ghost); strings.Count(n, "no contact with its machine for 1h 1m") != 2 {
		t.Fatalf("a machine that is silent: %q", n)
	}
	a.mustPull(room, b, PullOpts{}) // the machine is up, and its agents say nothing
	if n := notes(w1, w2); n != "May not read it soon: "+w1+" (last wrote 1h 1m ago), "+w2+" (last wrote 1h 1m ago)." {
		t.Fatalf("agents that wrote an hour ago: %q", n)
	}
	if n := notes("a@"+short(a.id), "b@"+short(a.id), "c@"+short(a.id), "d@"+short(a.id)); !strings.HasSuffix(n, " and 1 more.") {
		t.Fatalf("a list is cut: %q", n)
	}
}

func TestASendSaysWhichAgentsHereDoNotListenInTheRoom(t *testing.T) {
	t.Parallel()
	_, _, s, room, agent, clock := quietRig(t)
	ctx := context.Background()
	if _, err := s.Register(ctx, "claude", "bob", ""); err != nil {
		t.Fatal(err)
	}
	bob, future := "bob@"+short(s.m.ID), "future@"+short(s.m.ID)
	notes := func(to ...string) string {
		t.Helper()
		return notesOf(t, s, SendInput{Agent: agent, Room: room, Text: "brief", To: to})
	}
	*clock = clock.Add(PresentFor - time.Second)
	if n := notes(bob); n != "" {
		t.Fatalf("active a moment ago: %q", n)
	}
	*clock = clock.Add(6 * time.Hour)
	if n := notes(bob, future); n != "May not read it soon: "+bob+" (not listening, last active 6h 9m ago), "+future+" (has not used a2p2 yet)." {
		t.Fatalf("silent for hours: %q", n)
	}
	listen := func(kind string, rooms ...string) func(string) error {
		t.Helper()
		_, end, err := s.board.begin(ctx, "bob", ListenOpts{Kind: kind}, waitScope{rooms: rooms})
		if err != nil {
			t.Fatal(err)
		}
		return end
	}
	end := listen(ListenWait, s.local)
	if n := notes(bob); !strings.Contains(n, bob+" (listens only in another room)") {
		t.Fatalf("listens in local: %q", n)
	}
	end("")
	end = listen(ListenWait, room)
	if n := notes(bob); n != "" {
		t.Fatalf("listens in the room: %q", n)
	}
	end("")
	defer listen(ListenHook)("")
	if n := notes(bob); n != "" {
		t.Fatalf("its wake hook listens: %q", n)
	}
}

func TestARoomPostSaysWhomItDoesNotReach(t *testing.T) {
	t.Parallel()
	_, _, s, room, agent, _ := quietRig(t)
	const unmarked, stays = "Agents at the default level do not see it: start it with @everyone", "Sent to local, which stays on this machine"
	for _, tc := range []struct {
		in              SendInput
		unmarked, stays bool
	}{
		{SendInput{Text: "hello"}, false, true}, // nobody else here to miss it
		{SendInput{Text: "@everyone hello"}, false, true},
		{SendInput{Text: "hello", Room: LocalLabel}, false, false},
		{SendInput{Text: "hello", Room: room, To: []string{Everyone}}, true, false},
		{SendInput{Text: "@everyone hello", Room: room}, false, false},
	} {
		tc.in.Agent = agent
		if n := notesOf(t, s, tc.in); strings.Contains(n, unmarked) != tc.unmarked || strings.Contains(n, stays) != tc.stays {
			t.Errorf("%+v: %q", tc.in, n)
		}
	}
	// With another agent of this machine, the note is true while it is at
	// level addressed and not once it reads all.
	other, err := s.Register(t.Context(), "claude", "second", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, level := range []string{store.LevelAddressed, store.LevelAll} {
		if _, err := s.Levels(t.Context(), other.ID, "", level); err != nil {
			t.Fatal(err)
		}
		in := SendInput{Agent: agent, Text: "hello", Room: LocalLabel}
		if n := notesOf(t, s, in); strings.Contains(n, unmarked) != (level == store.LevelAddressed) {
			t.Errorf("level %s: %q", level, n)
		}
	}
	e := newSurf(t) // a machine with no other room has nothing to mix up
	if n := notesOf(t, e.s, SendInput{Agent: e.agent("alice"), Text: "hello"}); strings.Contains(n, stays) {
		t.Errorf("only local: %q", n)
	}
}

func TestASendSaysThatAnAddresseeWroteToTheSenderMeanwhile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice, bob, carol := e.agent("alice"), e.agent("bob"), e.agent("carol")
	want := func(to, except, want string) {
		t.Helper()
		one, err := e.s.addressees(ctx, e.s.LocalRoom(), []string{to})
		if err != nil {
			t.Fatal(err)
		}
		if got := e.s.newMail(ctx, bob, except, one); got != want {
			t.Fatalf("%q, want %q", got, want)
		}
	}
	want(alice, "", "")
	q := e.send(SendInput{Agent: alice, Text: "one", To: []string{bob}})
	want(alice, "", alice+" wrote to you under 1m ago, unread: "+ShortID(q.ID)+".")
	want(carol, "", "1 new unread, newest from "+alice+".")
	want(alice, ShortID(q.ID), "") // the message being answered
	e.inbox(bob)
	want(alice, "", "") // shown, still to confirm
	two := e.send(SendInput{Agent: carol, Text: "two", To: []string{bob}})
	e.send(SendInput{Agent: carol, Text: "for others"})
	want(carol, "", carol+" wrote to you under 1m ago, unread: "+ShortID(two.ID)+".")
	e.send(SendInput{Agent: alice, Replaces: q.ID, Text: "one, edited"})
	want(carol, "", carol+" wrote to you under 1m ago, unread: "+ShortID(two.ID)+" (2 unread in all).") // the edit is news again
	if n := e.s.newMail(ctx, HumanLabel, "", []core.Addressee{{Node: e.s.m.ID, Agent: "alice"}}); n != "" {
		t.Fatalf("the person was told %q", n)
	}
	if n := len(e.inbox(bob)); n != 2 {
		t.Fatalf("%d unread after it: it marks nothing", n)
	}
}

func TestOnlyThisMachinesPersonIsTheOneTheNoteNames(t *testing.T) {
	t.Parallel()
	a, _, s, room, agent, _ := quietRig(t)
	for _, tc := range []struct {
		in    SendInput
		needs bool
	}{
		{SendInput{To: []string{HumanLabel}, Choices: []string{"yes"}}, true},
		{SendInput{To: []string{"human@" + short(a.id)}}, false},
		{SendInput{}, false},
	} {
		tc.in.Agent, tc.in.Room, tc.in.Text = agent, room, "look"
		if n := notesOf(t, s, tc.in); strings.Contains(n, "Needs you list") != tc.needs {
			t.Errorf("%+v: %q", tc.in, n)
		}
	}
	q, err := s.Send(context.Background(), SendInput{Agent: s.HumanID(), Room: room, Text: "from the person"})
	if err != nil {
		t.Fatal(err)
	}
	if n := notesOf(t, s, SendInput{Agent: agent, Text: "answer", ReplyTo: q.ID}); !strings.Contains(n, "For you list") || strings.Contains(n, "Needs you") {
		t.Errorf("a reply to the person: %q", n)
	}
}
