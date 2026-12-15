package node

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

// A short id (its first 12 hex characters, as the CLI and the tools show
// it) works wherever a message id is taken: reply_to, replaces, ack,
// thread and its after, history's before, skipped's before and trace, in
// either case. A full id still works, and a prefix shorter than 12 is
// refused.
func TestAShortIDPrefixResolvesWhereverAMessageIDIsTaken(t *testing.T) {
	e := newSurf(t)
	ctx := context.Background()
	alice, bob := e.agent("alice"), e.agent("bob")
	q := e.send(SendInput{Agent: alice, Text: "Which clock should the retry use?", To: []string{bob}})
	short := ShortID(q.ID)
	if len(short) != ShortIDLen || !strings.HasPrefix(q.ID, short) {
		t.Fatalf("short id %q of %q", short, q.ID)
	}
	e.read(bob)
	r := e.send(SendInput{Agent: bob, Text: "The scheduler clock.", ReplyTo: strings.ToUpper(short)})
	if es := e.read(alice); len(es) != 1 || es[0].ID != r.ID || es[0].Parent != q.ID {
		t.Fatalf("reply to a short id: %+v, want parent %q", es, q.ID)
	}
	if _, err := e.s.Ack(ctx, bob, short, ""); err != nil {
		t.Fatalf("ack by short id: %v", err)
	}
	th, err := e.s.Thread(ctx, alice, short, "")
	if err != nil || len(th) != 2 || th[0].ID != q.ID {
		t.Fatalf("thread by short id = %+v, %v", th, err)
	}
	if th, err = e.s.Thread(ctx, alice, short, ShortID(q.ID)); err != nil || len(th) != 1 || th[0].ID != r.ID {
		t.Fatalf("thread after a short id = %+v, %v", th, err)
	}
	if older, err := e.s.History(ctx, "", "", ShortID(r.ID), 0); err != nil || len(older) != 1 || older[0].ID != q.ID {
		t.Fatalf("history before a short id = %+v, %v", older, err)
	}
	if _, err := e.s.Skipped(ctx, alice, "", ShortID(r.ID), 0); err != nil {
		t.Fatalf("skipped before a short id: %v", err)
	}
	tr, err := e.s.Trace(ctx, short)
	if err != nil || tr.ID != q.ID || len(tr.Handled) != 1 {
		t.Fatalf("trace by short id = %+v, %v", tr, err)
	}
	w := e.send(SendInput{Agent: alice, Text: "first draft", To: []string{bob}})
	if _, err := e.s.Send(ctx, SendInput{Agent: alice, Text: "second draft", Replaces: ShortID(w.ID)}); err != nil {
		t.Fatalf("replace by short id: %v", err)
	}
	if _, err := e.s.Trace(ctx, q.ID); err != nil {
		t.Fatalf("trace by full id: %v", err)
	}
	if _, err := e.s.Ack(ctx, bob, q.ID[:ShortIDLen-1], ""); !isUser(err) || !strings.Contains(err.Error(), "too short") {
		t.Fatalf("an 11-character prefix: %v", err)
	}
	if _, err := e.s.Trace(ctx, strings.Repeat("0", ShortIDLen)); !isUser(err) {
		t.Fatalf("a prefix of no message: %v", err)
	}
}

// Two messages whose ids start alike are not told apart by that start: a
// prefix both start with is refused, and the refusal names neither; a
// longer prefix resolves. Inbox marks both IDsFull, so text shows their ids
// in full, which resolve. (The short length is lowered so that two ids
// share one without hashing 2^48 headers.)
func TestAnAmbiguousIDPrefixIsRefusedWithoutNamingTheMessages(t *testing.T) {
	shortLen = 2
	defer func() { shortLen = ShortIDLen }()
	e := newSurf(t)
	ctx := context.Background()
	alice, bob := e.agent("alice"), e.agent("bob")
	by := map[string]string{}
	var a, b string
	for i := 0; i < 400 && a == ""; i++ {
		m := e.send(SendInput{Agent: alice, Text: "message", To: []string{bob}})
		if o, ok := by[m.ID[:2]]; ok {
			a, b = o, m.ID
		}
		by[m.ID[:2]] = m.ID
	}
	if a == "" {
		t.Fatal("no two ids share their first two characters")
	}
	_, err := e.s.Ack(ctx, bob, a[:2], "")
	if !isUser(err) || !strings.Contains(err.Error(), "more than one message") || strings.Contains(err.Error(), a[:3]) || strings.Contains(err.Error(), b[:3]) {
		t.Fatalf("an ambiguous prefix: %v", err)
	}
	if _, err := e.s.Trace(ctx, a[:2]); !isUser(err) {
		t.Fatalf("trace of an ambiguous prefix: %v", err)
	}
	// A collision can take more than one inbox page. Read one preview's
	// worth at a time so both IDs must also appear in the preview checks.
	var listed []string
	for {
		u, err := e.s.Unread(ctx, bob, "", true)
		if err != nil {
			t.Fatal(err)
		}
		page, err := e.s.Inbox(ctx, bob, "", InboxOpts{Limit: maxFirstLines})
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Entries) == 0 || len(page.Entries) != len(u.First) {
			t.Fatalf("page has %d entries, preview has %d", len(page.Entries), len(u.First))
		}
		for i, x := range page.Entries {
			if x.ID == a || x.ID == b {
				if !x.IDsFull || u.First[i].ID != x.ID || !u.First[i].IDsFull {
					t.Fatalf("ambiguous ID in inbox or preview: %+v %+v", x, u.First[i])
				}
				listed = append(listed, x.ID)
			}
		}
		if page.More == 0 {
			break
		}
		e.confirmPage(bob, page.Entries)
	}
	if !slices.Equal(listed, []string{a, b}) {
		t.Fatalf("inbox showed %v, want %s and %s", listed, a, b)
	}
	// An id not held here (an unheld parent) whose short id a held message
	// has: its short id would lead to that message, so it is shown in full.
	unheld := []Entry{{ID: a[:2] + strings.Repeat("0", 62)}, {ID: "ff" + strings.Repeat("0", 62)}}
	if a[:2] == "ff" {
		unheld[1].ID = "fe" + strings.Repeat("0", 62)
	}
	if err := e.s.markShortShared(ctx, unheld); err != nil || !unheld[0].IDsFull {
		t.Fatalf("an unheld id sharing a held message's short id: %+v %v", unheld, err)
	}
	n := 2
	for a[:n] == b[:n] {
		n++
	}
	if tr, err := e.s.Trace(ctx, a[:n]); err != nil || tr.ID != a {
		t.Fatalf("a longer prefix = %+v, %v", tr, err)
	}
}

// A prefix resolves only among the rooms this machine holds now: a
// message of a room it left is not found by its short id, as by its full
// one.
func TestAnIDPrefixFromARoomTheCallerCannotSeeIsNotResolved(t *testing.T) {
	e := newSurf(t)
	ctx := context.Background()
	alice := e.agent("alice")
	room, err := e.s.CreateRoom(ctx, "team")
	if err != nil {
		t.Fatal(err)
	}
	m := e.send(SendInput{Agent: alice, Room: room.ID, Text: "in the team room"})
	if tr, err := e.s.Trace(ctx, ShortID(m.ID)); err != nil || tr.ID != m.ID {
		t.Fatalf("before leaving: %+v, %v", tr, err)
	}
	if err := e.s.Leave(ctx, room.ID); err != nil {
		t.Fatal(err)
	}
	var kept bool
	if err := e.st.View(ctx, func(rd *store.Reader) error {
		_, kept, err = rd.Record(room.ID, m.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{ShortID(m.ID), m.ID} {
		if _, err := e.s.Trace(ctx, id); !isUser(err) {
			t.Fatalf("trace %s of a room left (record still stored: %v): %v", id, kept, err)
		}
		if _, err := e.s.Send(ctx, SendInput{Agent: alice, Text: "answer", ReplyTo: id}); !isUser(err) {
			t.Fatalf("reply to %s of a room left: %v", id, err)
		}
	}
}

// A reply carries the first words of the message it answers (ParentLine),
// its newest text, when the parent's text is here; not when the parent
// was withdrawn.
func TestAReplyShowsTheStartOfTheMessageItAnswers(t *testing.T) {
	e := newSurf(t)
	ctx := context.Background()
	alice, bob := e.agent("alice"), e.agent("bob")
	q1 := e.send(SendInput{Agent: alice, Text: "QUESTION: should the retry use the scheduler clock or the wall clock?\nDefault: scheduler.", To: []string{bob}})
	q2 := e.send(SendInput{Agent: alice, Text: "\n  May I rename waitFor?", To: []string{bob}})
	e.read(bob)
	e.send(SendInput{Agent: bob, Text: "Scheduler clock.", ReplyTo: ShortID(q1.ID)})
	e.send(SendInput{Agent: bob, Text: "No.", ReplyTo: q2.ID})
	got := map[string]string{}
	for _, x := range e.read(alice) {
		got[x.Parent] = x.ParentLine
	}
	if got[q1.ID] != "QUESTION: should the retry use the scheduler clock..." || got[q2.ID] != "May I rename waitFor?" {
		t.Fatalf("parent lines %q", got)
	}
	// Edited after the answer: no words, since the answer may be to the
	// first text and must not read as agreeing to the new one (D62).
	if _, err := e.s.Send(ctx, SendInput{Agent: alice, Text: "QUESTION: may I delete the logs?", Replaces: q1.ID}); err != nil {
		t.Fatal(err)
	}
	th1, err := e.s.Thread(ctx, alice, q1.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range th1 {
		if x.Parent == q1.ID && x.ParentLine != "" {
			t.Fatalf("a reply to an edited message: %+v", x)
		}
	}
	if _, err := e.s.Send(ctx, SendInput{Agent: alice, Text: "", Replaces: q2.ID}); err != nil {
		t.Fatal(err)
	}
	th, err := e.s.Thread(ctx, alice, q2.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range th {
		if x.Parent == q2.ID && (x.ParentLine != "" || x.ParentState != ParentWithdrawn) {
			t.Fatalf("a reply to a withdrawn message: %+v", x)
		}
	}
	if s := startWords(strings.Repeat("x", 100)); len([]rune(s)) != parentLineRunes+3 {
		t.Fatalf("one long word: %q", s)
	}
}
