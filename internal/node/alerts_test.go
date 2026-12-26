package node

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	_ "modernc.org/sqlite"
)

func TestAlertsListQuestionsWaitingForThePerson(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice := e.agent("alice")
	e.send(SendInput{Agent: alice, Text: "for everyone"})
	q := e.send(SendInput{Agent: alice, Text: "Ship it?", Choices: []string{"yes"}, To: []string{e.s.HumanID()}})
	as, err := e.s.Alerts(ctx, 0)
	if err != nil || len(as) != 1 || as[0].Kind != AlertQuestion || as[0].ID != q.ID || as[0].Room != e.s.LocalRoom() ||
		as[0].Text != alice+" [this machine] asks: Ship it?" {
		t.Fatalf("alerts: %+v %v", as, err)
	}
}

func TestAsksTellsTheAsksFromTheNotes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		e    Entry
		want bool
	}{
		{Entry{Choices: []string{"yes"}}, true},
		{Entry{}, false},
		{Entry{Asked: true}, true},
		{Entry{Choices: []string{"yes"}, Parent: "m_1"}, true},
		{Entry{Parent: "m_1"}, false},
	} {
		if got := Asks(tc.e); got != tc.want {
			t.Errorf("Asks(%+v) = %v, want %v", tc.e, got, tc.want)
		}
	}
}

func TestAlertsDoNotListAReplyToThePersonAsAQuestion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice := e.agent("alice")
	human := e.s.HumanID()
	h := e.send(SendInput{Agent: human, Text: "status?"})
	r := e.send(SendInput{Agent: alice, ReplyTo: h.ID, Text: "all done", To: []string{human}})
	q := e.send(SendInput{Agent: alice, Text: "Ship it?", Choices: []string{"yes"}, To: []string{human}})
	qs, err := e.s.Questions(ctx)
	if err != nil || len(qs) != 2 {
		t.Fatalf("questions %+v %v, want the reply and the question both listed", qs, err)
	}
	as, err := e.s.Alerts(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, a := range as {
		if a.Kind == AlertQuestion {
			kinds = append(kinds, a.ID)
		}
	}
	if len(kinds) != 1 || kinds[0] != q.ID {
		t.Errorf("question alerts %v, want only %s, not the reply %s", kinds, q.ID, r.ID)
	}
}

func TestThePersonsAnswerClosesTheQuestion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice, human := e.agent("alice"), e.s.HumanID()
	open := func() []Entry {
		t.Helper()
		qs, err := e.s.Questions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return qs
	}
	ask := func() string {
		return e.send(SendInput{Agent: alice, Text: "Which?", Choices: []string{"a", "b"}, To: []string{human}}).ID
	}
	q, other := ask(), ask()
	e.send(SendInput{Agent: e.agent("bob"), ReplyTo: q, Text: "a"})
	if qs := open(); len(qs) != 2 {
		t.Fatalf("before the answer: %+v", qs)
	}
	e.send(SendInput{Agent: human, ReplyTo: q[:12], Text: "a"})
	if qs := open(); len(qs) != 1 || qs[0].ID != other {
		t.Fatalf("after the answer: %+v", qs)
	}

	r := e.send(SendInput{Agent: human, ReplyTo: other, Text: "b"})
	e.send(SendInput{Agent: alice, Replaces: other, Text: "Which one now?"})
	e.s.answered(ctx, human, other, r.ReplyVersion)
	e.s.answered(ctx, human, other, "")
	if qs := open(); len(qs) != 1 || qs[0].Text != "Which one now?" {
		t.Fatalf("an answer to the older text: %+v", qs)
	}
}

func TestAReplacementOfAQuestionIsAQuestion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice := e.agent("alice")
	human := e.s.HumanID()
	q := e.send(SendInput{Agent: alice, Text: "Deploy to staging?", To: []string{human}})
	e.read(human)
	if qs, _ := e.s.Questions(ctx); len(qs) != 0 {
		t.Fatalf("read question still listed: %+v", qs)
	}
	e.send(SendInput{Agent: alice, Replaces: q.ID, Text: "Deploy to production?"})
	qs, err := e.s.Questions(ctx)
	if err != nil || len(qs) != 1 || qs[0].ID != q.ID || qs[0].Kind != EntryReplaced || qs[0].Text != "Deploy to production?" {
		t.Fatalf("replaced question: %+v %v", qs, err)
	}
}

func missingAlerts(t *testing.T, n *lnode) []string {
	t.Helper()
	as, err := n.r.Alerts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, a := range as {
		if a.Kind == AlertMissing {
			ids = append(ids, a.ID)
		}
	}
	return ids
}

func TestNoMissingAlertForTextWhoseReadabilityIsUndecided(t *testing.T) {
	t.Parallel()
	a, b, room := twoAdmins(t)
	a.register("alice")
	a.send(room, "alice", "u1")
	for _, r := range a.records(room) {
		b.take(r)
	}
	a2 := newLNodeAs(t, "a2", "a", a.clock)
	a2.pin(room, a)
	a2.register("alice")
	x1 := a2.send(room, "alice", "x1")
	e := newLNode(t, "e", a.clock)
	b.change(room, Change{Kind: core.EntryAdd, Target: e.id, Name: "eee"})
	e.pin(room, b)
	e.pull(room, b)
	e.register("erin")
	if out := e.take(recordOf(t, a2, room, x1)); out != store.OutcomeStored {
		t.Fatalf("x1: %s", out)
	}
	if h, _ := e.held(room, x1); h.Reason != store.ReasonMissing {
		t.Fatalf("undecided text: %+v", h)
	}
	*e.clock = e.clock.Add(MissingAlertAfter + time.Hour)
	if ids := missingAlerts(t, e); len(ids) != 0 {
		t.Fatalf("undecided text alerted: %v", ids)
	}
}

func TestNoMissingAlertBeforeTheReadersStartOrPastRetention(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	room := a.create("team")
	a.register("alice")
	before := a.send(room, "alice", "before b was added")
	a.change(room, Change{Kind: core.EntryAdmin, Target: b.id, Name: "bee", History: true})
	b.pin(room, a)
	b.pull(room, a)
	b.register("bea")
	after := a.send(room, "alice", "after b was added")
	for _, id := range []string{before, after} {
		if out := b.take(recordOf(t, a, room, id).WithoutBody()); out != store.OutcomeStored {
			t.Fatalf("%s: %s", id, out)
		}
	}
	*clock = clock.Add(MissingAlertAfter + time.Hour)
	if ids := missingAlerts(t, b); !slices.Equal(ids, []string{after}) {
		t.Fatalf("missing alerts %v, want only %s (before %s)", ids, after, before)
	}
	*clock = clock.Add(store.Retention)
	if ids := missingAlerts(t, b); len(ids) != 0 {
		t.Fatalf("text past retention alerted: %v", ids)
	}
}

func TestARoomEveryOtherMemberKeepsRefusingMayHaveRemovedThisMachine(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	now := time.Now()
	refused := map[string]time.Time{}
	e.s.notMb = func(string) map[string]time.Time { return refused }
	r := RoomInfo{ID: "r_x", Members: []MemberInfo{{Node: e.s.m.ID}, {Node: "p1"}, {Node: "p2"}}}
	if e.s.mayBeRemoved(r) {
		t.Fatal("nobody refused")
	}
	refused["p1"] = now.Add(-time.Hour)
	if e.s.mayBeRemoved(r) {
		t.Fatal("p2 still answers")
	}
	refused["p2"] = now.Add(-time.Minute)
	if e.s.mayBeRemoved(r) {
		t.Fatal("p2 refused only a minute ago")
	}
	refused["p2"] = now.Add(-MaybeRemovedAfter - time.Second)
	if !e.s.mayBeRemoved(r) {
		t.Fatal("every other member kept refusing")
	}
	if e.s.mayBeRemoved(RoomInfo{ID: e.s.LocalRoom(), Members: []MemberInfo{{Node: e.s.m.ID}}}) {
		t.Fatal("the local room")
	}
}

func TestTextMissingForADayIsAnAlert(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	e.agent("alice")
	fresh := putHeaderOnly(t, e, time.Now().Add(-time.Hour))
	as, err := e.s.Alerts(ctx, 0)
	if err != nil || len(as) != 0 {
		t.Fatalf("an hour missing: %+v %v", as, err)
	}
	e2 := newSurfKey(t, 9, Network{}, nil, nil)
	e2.agent("alice")
	old := putHeaderOnly(t, e2, time.Now().Add(-25*time.Hour))
	as, err = e2.s.Alerts(ctx, 0)
	if err != nil || len(as) != 1 || as[0].Kind != AlertMissing || as[0].ID != old || as[0].Room != e2.s.LocalRoom() {
		t.Fatalf("a day missing: %+v %v (fresh %s)", as, err, fresh)
	}
}

func TestQuestionsForThePersonAreListedUntilAnsweredWhateverTheBacklog(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice := e.agent("alice")
	human := e.s.HumanID()
	for i := 0; i < MaxInboxLimit+5; i++ {
		e.send(SendInput{Agent: alice, Text: "noise", To: []string{Everyone}})
	}
	q1 := e.send(SendInput{Agent: alice, Text: "Choose a branch", To: []string{human}})
	q2 := e.send(SendInput{Agent: alice, Text: "Ship?", Choices: []string{"yes", "no"}, To: []string{human}})
	ids := func() []string {
		qs, err := e.s.Questions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, q := range qs {
			out = append(out, q.ID)
		}
		return out
	}

	if got := ids(); len(got) != 2 || !slices.Contains(got, q1.ID) || !slices.Contains(got, q2.ID) {
		t.Fatalf("questions %v, want %s %s", got, q1.ID, q2.ID)
	}

	e.send(SendInput{Agent: human, ReplyTo: q1.ID, Text: "main"})
	if got := ids(); len(got) != 1 || got[0] != q2.ID {
		t.Fatalf("after answering: %v", got)
	}
}
