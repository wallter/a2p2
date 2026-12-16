package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// D117: inbox --after, --from, --first, --thread with --wait, and exit status 3.

type waitWorld struct {
	d             *daemonForCLI
	alice, carol  string
	sendTo        func(t *testing.T, x inboxStep, from, text string, to ...string) string
	bobID, rootID string
}

// world makes a daemon whose step runs before each inbox call, with bob,
// alice and carol registered on the surface. bob's root message is rootID.
func world(t *testing.T, step func(w *waitWorld, x inboxStep)) *waitWorld {
	t.Helper()
	shortTurns(t, 100*time.Millisecond, 10*time.Millisecond, time.Second)
	w := &waitWorld{}
	w.d = inboxSteps(t, func(x inboxStep) bool {
		if step != nil && w.bobID != "" {
			step(w, x)
		}
		return false
	})
	ctx := context.Background()
	reg := func(label string) string {
		a, err := w.d.s.Register(ctx, "test", label, "/w/"+label)
		if err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	bob := reg("bob")
	ids := map[string]string{"bob": bob, "alice": reg("alice"), "carol": reg("carol")}
	w.alice, w.carol = ids["alice"], ids["carol"]
	w.sendTo = func(t *testing.T, x inboxStep, from, text string, to ...string) string {
		t.Helper()
		var addr []string
		for _, l := range to {
			addr = append(addr, ids[l])
		}
		s, err := w.d.s.Send(ctx, node.SendInput{Agent: ids[from], Room: "local", Text: text, To: addr})
		if err != nil {
			t.Error(err)
		}
		return s.ID
	}
	root, err := w.d.s.Send(ctx, node.SendInput{Agent: bob, Room: "local", Text: "root of the thread"})
	if err != nil {
		t.Fatal(err)
	}
	w.rootID, w.bobID = root.ID, bob
	return w
}

func (w *waitWorld) reply(t *testing.T, from, text string, to ...string) {
	t.Helper()
	ids := map[string]string{"alice": w.alice, "carol": w.carol}
	var addr []string
	for _, l := range to {
		addr = append(addr, ids[l])
	}
	if _, err := w.d.s.Send(context.Background(), node.SendInput{Agent: ids[from], Room: "local", Text: text, ReplyTo: w.rootID, To: addr}); err != nil {
		t.Error(err)
	}
}

func TestCLIInboxConfirmsOnlyAfterWritingThePage(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	for _, flags := range [][]string{nil, {"--json"}} {
		d.mailBob(t, "alice", "first body")
		d.mailBob(t, "alice", "second body")
		args := append([]string{"--as", "bob"}, flags...)
		d.brokenOut = true
		if _, _, err := d.run(t, false, "", "inbox", args...); exitCode(err) != 1 {
			t.Fatalf("failed output with %v: want exit 1, got %v", flags, err)
		}
		d.brokenOut = false
		out, _, err := d.run(t, false, "", "inbox", args...)
		if err != nil || !strings.Contains(out, "first body") || !strings.Contains(out, "second body") {
			t.Fatalf("missing mail with %v: %q %v", flags, out, err)
		}
		if flags != nil && !json.Valid([]byte(out)) {
			t.Fatalf("invalid JSON: %q", out)
		}
		out, _, err = d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--json")
		var page localapi.InboxResp
		if decode := json.Unmarshal([]byte(out), &page); err != nil || decode != nil || len(page.Entries) != 0 {
			t.Fatalf("after read with %v: %q err=%v decode=%v", flags, out, err, decode)
		}
	}
}

func TestThreadWaitPreservesTextWithoutConfirmingTheReply(t *testing.T) {
	w := world(t, nil)
	const text = "<build> & test"
	w.reply(t, "alice", text)
	args := []string{"--as", "bob", "--thread", w.rootID, "--after", w.rootID, "--wait", "2"}
	for _, extra := range [][]string{nil, {"--json"}} {
		flags := append(args, extra...)
		w.d.brokenOut = true
		if _, _, err := w.d.run(t, false, "", "inbox", flags...); exitCode(err) != 1 {
			t.Fatalf("failed thread output: %v", err)
		}
		w.d.brokenOut = false
		out, _, err := w.d.run(t, false, "", "inbox", flags...)
		if err != nil || !strings.Contains(out, text) {
			t.Fatalf("thread: %q %v", out, err)
		}
		if extra != nil {
			var page struct {
				Entries   []localapi.Entry
				ThreadNew bool `json:"thread_new"`
				Other     int  `json:"other_unread"`
			}
			if err := json.Unmarshal([]byte(out), &page); err != nil || !page.ThreadNew || page.Other != 0 ||
				len(page.Entries) != 2 || page.Entries[1].Text != text ||
				strings.Count(out, "\n") != 1 || !strings.HasSuffix(out, "\n") {
				t.Fatalf("thread JSON: %q %v", out, err)
			}
		}
	}
	if out, _, err := w.d.run(t, false, "", "inbox", "--as", "bob", "--peek"); err != nil || !strings.Contains(out, text) {
		t.Fatalf("reply should still be unread: %q %v", out, err)
	}
}

func TestInboxWithoutWaitThatFindsNothingExitsZero(t *testing.T) {
	w := world(t, nil)
	for _, args := range [][]string{{"inbox", "--as", "bob"}, {"inbox", "--as", "bob", "--peek"}, {"inbox", "--as", "bob", "--peek", "--first", "DONE"}, {"inbox", "--as", "bob", "--wait", "0"}} {
		out, _, err := w.d.run(t, false, "", args[0], args[1:]...)
		if err != nil || exitCode(err) != 0 || !strings.Contains(out, "no ") {
			t.Fatalf("%v: %q %v", args, out, err)
		}
	}
}

func TestExitStatusThreeIsOnlyForAWaitThatRanOutAndIsNotTheOthers(t *testing.T) {
	for err, want := range map[error]int{nil: 0, errWaitRanOut: 3, errUsage: 2, &localapi.Error{User: true, Msg: "x"}: 2, errors.New("boom"): 1} {
		if got := exitCode(err); got != want {
			t.Errorf("%v: %d, want %d", err, got, want)
		}
	}
	if exitWaitRanOut != 3 {
		t.Fatal("the documented status is 3")
	}
}

func TestPeekWaitAfterSkipsOldUnreadAndEndsOnNewMail(t *testing.T) {
	w := world(t, func(w *waitWorld, x inboxStep) {
		if x.n == 3 {
			w.sendTo(t, x, "alice", "fresh news", "bob")
		}
	})
	w.sendTo(t, inboxStep{}, "alice", "stale news", "bob")
	out, _, _ := w.d.run(t, false, "", "inbox", "--as", "bob", "--peek")
	i := strings.Index(out, "id ")
	if i < 0 {
		t.Fatalf("no id: %q", out)
	}
	old := out[i+3 : i+15]
	out, _, err := w.d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--wait", "30", "--after", old)
	if err != nil || !strings.Contains(out, "fresh news") || strings.Contains(out, "stale news") {
		t.Fatalf("%q %v", out, err)
	}
	// Nothing was confirmed: both are still unread.
	out, _, _ = w.d.run(t, false, "", "inbox", "--as", "bob", "--peek")
	if !strings.Contains(out, "stale news") || !strings.Contains(out, "fresh news") {
		t.Fatalf("unread: %q", out)
	}
}

func TestAfterAnUnknownMessageIsARefusedRequest(t *testing.T) {
	w := world(t, nil)
	_, _, err := w.d.run(t, false, "", "inbox", "--as", "bob", "--after", strings.Repeat("ab", 16))
	if err == nil || exitCode(err) != 2 {
		t.Fatalf("%v", err)
	}
}

func TestFromAndFirstWaitDoesNotEndOnAMessageTheyReject(t *testing.T) {
	w := world(t, func(w *waitWorld, x inboxStep) {
		switch x.n {
		case 2:
			w.sendTo(t, x, "alice", "DONE: by the wrong author", "bob")
			w.sendTo(t, x, "carol", "still going", "bob")
		case 4:
			w.sendTo(t, x, "carol", "DONE: the right one", "bob")
		}
	})
	out, _, err := w.d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--wait", "30", "--from", "carol", "--first", "DONE:")
	if err != nil || !strings.Contains(out, "the right one") || strings.Contains(out, "wrong author") || strings.Contains(out, "still going") {
		t.Fatalf("%q %v", out, err)
	}
	// Filters that match nothing within the wait: exit 3.
	out, _, err = w.d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--wait", "1", "--first", "BLOCKED")
	if !errors.Is(err, errWaitRanOut) || !strings.Contains(out, "no matching unread messages") {
		t.Fatalf("%q %v", out, err)
	}
}

func TestThreadWaitEndsOnAReplyAndPrintsTheThread(t *testing.T) {
	w := world(t, func(w *waitWorld, x inboxStep) {
		if x.n == 2 {
			w.reply(t, "alice", "the answer", "carol") // not for bob: not unread
		}
	})
	out, _, err := w.d.run(t, false, "", "inbox", "--as", "bob", "--thread", w.rootID, "--wait", "30")
	if err != nil || !strings.Contains(out, "root of the thread") || !strings.Contains(out, "the answer") || strings.Contains(out, "other unread") {
		t.Fatalf("%q %v", out, err)
	}
}

func TestThreadWaitEndsOnOtherMailAndSaysHowManyOtherAreUnread(t *testing.T) {
	w := world(t, func(w *waitWorld, x inboxStep) {
		if x.n == 2 {
			w.sendTo(t, x, "carol", "something else", "bob")
		}
	})
	out, _, err := w.d.run(t, false, "", "inbox", "--as", "bob", "--thread", w.rootID, "--wait", "30")
	if err != nil || !strings.Contains(out, "root of the thread") || !strings.Contains(out, "1 other unread message(s): run a2p2 inbox") || strings.Contains(out, "something else") {
		t.Fatalf("%q %v", out, err)
	}
	out, _, _ = w.d.run(t, false, "", "inbox", "--as", "bob", "--peek")
	if !strings.Contains(out, "something else") {
		t.Fatalf("it is still unread: %q", out)
	}
}

func TestThreadWaitJSONAddsOtherUnreadAndTimesOutWithExitThree(t *testing.T) {
	w := world(t, func(w *waitWorld, x inboxStep) {
		if x.n == 2 {
			w.sendTo(t, x, "carol", "something else", "bob")
		}
	})
	out, _, err := w.d.run(t, false, "", "inbox", "--json", "--as", "bob", "--thread", w.rootID, "--wait", "30")
	var got map[string]json.RawMessage
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || string(got["other_unread"]) != "1" || got["entries"] == nil {
		t.Fatalf("%q %v", out, err)
	}
	// Nothing new now: the thread wait runs out.
	if _, _, err := w.d.run(t, false, "", "inbox", "--as", "carol"); err != nil {
		t.Fatal(err)
	}
	out, _, err = w.d.run(t, false, "", "inbox", "--as", "carol", "--thread", w.rootID, "--wait", "1")
	if !errors.Is(err, errWaitRanOut) || !strings.Contains(out, "root of the thread") || !strings.Contains(out, "nothing new") {
		t.Fatalf("%q %v", out, err)
	}
}

func TestThreadWaitAfterStillPrintsTheWholeThread(t *testing.T) {
	w := world(t, nil)
	w.reply(t, "alice", "a new reply", "carol")
	out, _, err := w.d.run(t, false, "", "inbox", "--as", "bob", "--thread", w.rootID, "--after", w.rootID, "--wait", "2")
	if err != nil || !strings.Contains(out, "root of the thread") || !strings.Contains(out, "a new reply") {
		t.Fatalf("thread wait: %q, %v", out, err)
	}
}

// A reply commits during the first blocking call and the daemon restarts
// before it answers: the retry still measures from the baseline taken
// before that call, reports the reply and exits 0.
func TestThreadWaitStillSeesAReplyCommittedWhileTheDaemonRestarted(t *testing.T) {
	w := world(t, func(w *waitWorld, x inboxStep) {
		if x.n == 2 { // the first blocking call
			w.reply(t, "alice", "committed just before the restart", "carol")
			panic(http.ErrAbortHandler) // its answer never arrives
		}
	})
	out, _, err := w.d.run(t, false, "", "inbox", "--as", "bob", "--thread", w.rootID, "--wait", "3600")
	if err != nil || !strings.Contains(out, "committed just before the restart") || strings.Contains(out, "nothing new") {
		t.Fatalf("%q %v", out, err)
	}
}

func TestOldOtherUnreadMailDoesNotEndAThreadWaitAndItTimesOutWithExitThree(t *testing.T) {
	w := world(t, nil)
	w.sendTo(t, inboxStep{}, "carol", "waiting before the command", "bob")
	for range 2 { // every run, not only the first
		out, _, err := w.d.run(t, false, "", "inbox", "--as", "bob", "--thread", w.rootID, "--wait", "1")
		if !errors.Is(err, errWaitRanOut) || exitCode(err) != 3 || !strings.Contains(out, "nothing new") {
			t.Fatalf("%q %v", out, err)
		}
	}
}

func TestOtherMailArrivingDuringAThreadWaitEndsItAndTheCountIncludesTheBacklog(t *testing.T) {
	w := world(t, func(w *waitWorld, x inboxStep) {
		if x.n == 3 {
			w.sendTo(t, x, "carol", "arrived during", "bob")
		}
	})
	w.sendTo(t, inboxStep{}, "carol", "waiting before the command", "bob")
	out, _, err := w.d.run(t, false, "", "inbox", "--as", "bob", "--thread", w.rootID, "--wait", "30")
	if err != nil || !strings.Contains(out, "2 other unread message(s)") {
		t.Fatalf("%q %v", out, err)
	}
}

func TestAReplyEndsAThreadWaitWhileOldUnreadMailExists(t *testing.T) {
	w := world(t, func(w *waitWorld, x inboxStep) {
		if x.n == 3 {
			w.reply(t, "alice", "the answer", "carol")
		}
	})
	w.sendTo(t, inboxStep{}, "carol", "waiting before the command", "bob")
	out, _, err := w.d.run(t, false, "", "inbox", "--as", "bob", "--thread", w.rootID, "--wait", "30")
	if err != nil || !strings.Contains(out, "the answer") || !strings.Contains(out, "1 other unread message(s)") {
		t.Fatalf("%q %v", out, err)
	}
}

// A thread continuation uses thread order and never advances unread mail.
func TestImmediateThreadContinuesAfterMessageWithoutConfirmingMail(t *testing.T) {
	w := world(t, nil)
	w.reply(t, "alice", "first answer")
	w.reply(t, "carol", "second answer")
	entries, err := w.d.s.Thread(t.Context(), w.bobID, w.rootID, "")
	if err != nil || len(entries) != 3 {
		t.Fatalf("thread: %v, %d entries", err, len(entries))
	}
	read := func(after string) string {
		t.Helper()
		out, _, err := w.d.run(t, false, "", "inbox", "--as", "bob", "--json", "--thread", w.rootID[:12], "--after", after)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	var page localapi.Entries
	if err := json.Unmarshal([]byte(read(entries[1].ID[:12])), &page); err != nil || len(page.Entries) != 1 || page.Entries[0].ID != entries[2].ID {
		t.Fatalf("continuation: %+v, %v", page, err)
	}
	if err := json.Unmarshal([]byte(read(entries[2].ID)), &page); err != nil || len(page.Entries) != 0 {
		t.Fatalf("end: %+v, %v", page, err)
	}
	out, _, err := w.d.run(t, false, "", "inbox", "--as", "bob", "--peek")
	if err != nil || !strings.Contains(out, "first answer") || !strings.Contains(out, "second answer") {
		t.Fatalf("unread after continuation: %q, %v", out, err)
	}
	other := w.sendTo(t, inboxStep{}, "alice", "outside the thread", "bob")
	out, _, err = w.d.run(t, false, "", "inbox", "--as", "bob", "--thread", w.rootID, "--after", other)
	if exitCode(err) != 2 || out != "" || !strings.Contains(err.Error(), "not in this thread") {
		t.Fatalf("unrelated anchor: %q, %v", out, err)
	}
}

func TestImmediateThreadRefusesIgnoredOptions(t *testing.T) {
	w := world(t, nil)
	for _, pair := range [][]string{{"--room", "team"}, {"--limit", "1"}, {"--from", "bob"}, {"--first", "ready"}} {
		out, _, err := w.d.run(t, false, "", "inbox", "--as", "bob", "--thread", w.rootID, pair[0], pair[1])
		if exitCode(err) != 2 || out != "" || !strings.Contains(err.Error(), pair[0]) {
			t.Errorf("with %v: %q, %v", pair, out, err)
		}
	}
}
