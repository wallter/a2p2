package node

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// openIDs lists the questions that wait for the person, on the page's list and
// as doctor's alerts, which must agree.
func (e *surfEnv) openIDs() []string {
	e.t.Helper()
	ctx := context.Background()
	page, err := e.s.PageInbox(ctx, "")
	if err != nil {
		e.t.Fatal(err)
	}
	var out, alerts []string
	for _, q := range page.Questions {
		if Asks(q) {
			out = append(out, q.ID)
		}
		if q.Late {
			e.t.Errorf("%s is listed as late", q.ID)
		}
	}
	as, err := e.s.Alerts(ctx, 0)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, a := range as {
		if a.Kind == AlertQuestion {
			alerts = append(alerts, a.ID)
		}
	}
	if !slices.Equal(out, alerts) {
		e.t.Fatalf("the page lists %v, the alerts %v", out, alerts)
	}
	return out
}

// personReads is a2p2 inbox at the person's terminal.
func (e *surfEnv) personReads() InboxView {
	e.t.Helper()
	ctx, human := context.Background(), e.s.HumanID()
	v, err := e.s.Inbox(ctx, human, "", InboxOpts{})
	if err != nil {
		e.t.Fatal(err)
	}
	var reads []store.Read
	for _, x := range v.Entries {
		reads = append(reads, store.Read{Key: x.Key, Version: x.Version})
	}
	if _, err := e.s.Seen(ctx, human, reads); err != nil {
		e.t.Fatal(err)
	}
	return v
}

func (e *surfEnv) toPerson(agent, text string, choices ...string) string {
	e.t.Helper()
	return e.send(SendInput{Agent: agent, Text: text, Choices: choices, To: []string{HumanLabel}}).ID
}

func TestAQuestionReadInTheTerminalStillWaitsOnThePageAndInDoctor(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, human := e.agent("alice"), e.s.HumanID()
	q := e.toPerson(alice, "Deploy build 12 now?", "yes", "no")
	free := e.send(SendInput{Agent: alice, Text: "Which name?", To: []string{HumanLabel}, ClientRef: AskRef + "1"}).ID
	note := e.toPerson(alice, "Build 12 is done.")

	if v := e.personReads(); !slices.Equal(ids(v.Entries), []string{q, free, note}) || v.Questions != 2 {
		t.Fatalf("first read %v, %d wait", ids(v.Entries), v.Questions)
	}
	later := e.toPerson(alice, "Build 13 is done.")
	if v := e.personReads(); !slices.Equal(ids(v.Entries), []string{later}) || v.Questions != 2 {
		t.Fatalf("second read %v, %d wait: a question is printed once and counted until it is answered", ids(v.Entries), v.Questions)
	}
	e.restart()
	if got := e.openIDs(); !slices.Equal(got, []string{q, free}) {
		t.Fatalf("open %v, want %v", got, []string{q, free})
	}
	e.send(SendInput{Agent: human, ReplyTo: q, Text: "yes"})
	if got := e.openIDs(); !slices.Equal(got, []string{free}) {
		t.Fatalf("after the answer: %v", got)
	}
	if _, err := e.s.Ack(context.Background(), human, free, ""); err != nil {
		t.Fatal(err)
	}
	if v := e.personReads(); len(e.openIDs()) != 0 || len(v.Entries) != 0 || v.Questions != 0 {
		t.Fatalf("handled, and still there: %v, %d wait", ids(v.Entries), v.Questions)
	}
}

func TestAQuestionToThePersonEndsWhenItIsWithdrawnOrItsTextExpires(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	now := time.Now()
	e.now = func() time.Time { return now }
	e.restart()
	alice := e.agent("alice")
	q := e.toPerson(alice, "Deploy?", "yes", "no")
	old := e.toPerson(alice, "Which branch?", "a", "b")
	e.personReads()
	e.send(SendInput{Agent: alice, Replaces: q})
	if got := e.openIDs(); !slices.Equal(got, []string{old}) {
		t.Fatalf("after the withdrawal: %v", got)
	}
	now = now.Add(store.Retention + time.Hour)
	if got := e.openIDs(); len(got) != 0 {
		t.Fatalf("after its text expired: %v", got)
	}
	e.toPerson(alice, "Done.")
	e.personReads()
	if err := e.s.m.st.View(t.Context(), func(rd *store.Reader) error {
		if marks, err := rd.OpenQuestions(e.s.LocalRoom()); err != nil || len(marks) != 0 {
			t.Fatalf("marks of ended questions stay: %v %v", marks, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAnEditOfAQuestionIsShownAgainAndNeedsItsOwnAnswer(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice, human := e.agent("alice"), e.s.HumanID()
	q := e.toPerson(alice, "Deploy to staging?", "yes", "no")
	e.personReads()
	e.send(SendInput{Agent: alice, Replaces: q, Text: "Deploy to a test server?"})
	if v := e.personReads(); len(v.Entries) != 1 || v.Entries[0].Text != "Deploy to a test server?" || v.Questions != 1 {
		t.Fatalf("after an edit: %+v", v)
	}
	e.send(SendInput{Agent: human, ReplyTo: q, Text: "yes"})
	if _, err := e.s.Ack(ctx, human, q, ""); err != nil {
		t.Fatal(err)
	}
	if got := e.openIDs(); len(got) != 0 {
		t.Fatalf("after the answer: %v", got)
	}
	e.send(SendInput{Agent: alice, Replaces: q, Text: "Deploy to production?"})
	v := e.personReads()
	if len(v.Entries) != 1 || !slices.Equal(v.Entries[0].Choices, []string{"yes", "no"}) {
		t.Fatalf("an edit after the answer: %+v", v.Entries)
	}
	if got := e.openIDs(); !slices.Equal(got, []string{q}) {
		t.Fatalf("reading the edit answered it: %v", got)
	}
	// The report of the first version stands; the person still can put it away.
	if s, err := e.s.Ack(ctx, human, q, ""); err != nil || !s.Already {
		t.Fatalf("%+v %v", s, err)
	}
	if got := e.openIDs(); len(got) != 0 {
		t.Fatalf("after it was handled again: %v", got)
	}
}

func TestAPostWithChoicesToTheWholeRoomWaitsOnlyUntilItIsRead(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	id := e.send(SendInput{Agent: e.agent("alice"), Text: "Red or blue?", Choices: []string{"red", "blue"}}).ID
	if got := e.openIDs(); !slices.Equal(got, []string{id}) {
		t.Fatalf("before the read: %v", got)
	}
	if v := e.personReads(); len(v.Entries) != 1 || len(e.openIDs()) != 0 {
		t.Fatalf("after the read of %d: %v", len(v.Entries), e.openIDs())
	}
}

func TestOpenQuestionsNeverKeepNewMailFromThePerson(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice := e.agent("alice")
	for range MaxInboxLimit + 3 {
		e.toPerson(alice, "And this one?", "yes", "no")
	}
	last := e.toPerson(alice, "All done.")
	for range (MaxInboxLimit+3)/DefaultInboxLimit + 1 {
		v := e.personReads()
		if slices.Contains(ids(v.Entries), last) {
			return
		}
	}
	t.Fatal("the note behind the questions was never printed")
}

func TestTheSenderIsToldHowLongAMessageWaitsForThePerson(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice := e.agent("alice")
	for _, tc := range []struct {
		in   SendInput
		want string
	}{
		{SendInput{Text: "Deploy?", Choices: []string{"yes"}}, "until they answer"},
		{SendInput{Text: "Which name?", ClientRef: AskRef + "x"}, "until they answer"},
		{SendInput{Text: "Which name?"}, "until they read it"},
	} {
		tc.in.Agent, tc.in.To = alice, []string{HumanLabel}
		notes := strings.Join(e.s.SendNotes(context.Background(), tc.in, e.send(tc.in)), " ")
		if !strings.Contains(notes, tc.want) {
			t.Errorf("%+v: %q, want %q", tc.in, notes, tc.want)
		}
	}
}

// BenchmarkPersonWithAnOldOpenQuestion is what the page's poll and a2p2 inbox
// pay when a question that waits is older than all messages the person has read.
func BenchmarkPersonWithAnOldOpenQuestion(b *testing.B) {
	for _, posts := range []int{5_000, 60_000} {
		for _, open := range []bool{false, true} {
			b.Run(fmt.Sprintf("%d/open=%v", posts, open), func(b *testing.B) { benchOldQuestion(b, posts, open) })
		}
	}
}

func benchOldQuestion(b *testing.B, posts int, open bool) {
	e := newSurf(b)
	alice := e.agent("alice")
	want := 0
	if open {
		e.toPerson(alice, "Deploy?", "yes", "no")
		want = 1
	}
	for i := range posts {
		e.send(SendInput{Agent: alice, Text: "Update of the build, with a line of text as agents write it."})
		if (i+1)%DefaultInboxLimit == 0 {
			e.personReads()
		}
	}
	e.personReads()
	look := func(b *testing.B) {
		page, err := e.s.PageInbox(b.Context(), "")
		if err != nil || len(page.Questions) != want || len(page.Entries) != 0 {
			b.Fatalf("%d questions, %d entries, %v", len(page.Questions), len(page.Entries), err)
		}
	}
	b.Run("page after a start", func(b *testing.B) {
		for b.Loop() {
			b.StopTimer()
			e.restart()
			b.StartTimer()
			look(b)
		}
	})
	b.Run("page", func(b *testing.B) {
		for b.Loop() {
			look(b)
		}
	})
	b.Run("inbox of one new message", func(b *testing.B) {
		for b.Loop() {
			b.StopTimer()
			e.send(SendInput{Agent: alice, Text: "One more."})
			b.StartTimer()
			e.personReads()
		}
	})
}

func TestARetriedReportThatAQuestionIsHandledLeavesItsNewTextOpen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice, human := e.agent("alice"), e.s.HumanID()
	q := e.send(SendInput{Agent: alice, Text: "Which?", Choices: []string{"a", "b"}, To: []string{human}}).ID
	first, err := e.s.Questions(ctx)
	if err != nil || len(first) != 1 {
		t.Fatalf("%+v %v", first, err)
	}
	if _, err := e.s.PersonAck(ctx, q, first[0].Version); err != nil {
		t.Fatal(err)
	}
	e.send(SendInput{Agent: alice, Replaces: q, Text: "Which one now?"})
	if es, err := e.s.ShowPerson(ctx, "", func(Entry) bool { return true }); err != nil || len(es) != 1 {
		t.Fatalf("shown: %+v %v", es, err)
	}
	if h, err := e.s.Ack(ctx, human, q, first[0].Version); err != nil || !h.Already {
		t.Fatalf("again: %+v %v", h, err)
	}
	if qs, err := e.s.Questions(ctx); err != nil || len(qs) != 1 || qs[0].Text != "Which one now?" {
		t.Fatalf("the new text: %+v %v", qs, err)
	}
	now, _ := e.s.Questions(ctx)
	if _, err := e.s.Ack(ctx, human, q, now[0].Version); err != nil {
		t.Fatal(err)
	}
	if qs, _ := e.s.Questions(ctx); len(qs) != 0 {
		t.Fatalf("handled, and still open: %+v", qs)
	}
}
