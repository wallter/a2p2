package web

// "For you": a reply to the person (a message with a parent and no
// choices) is drawn apart from the messages that ask, and clearing it does
// what "Mark handled without replying" does for a question (D101). The
// page's script runs in node against the real handler
// (testdata/page_harness.js, foryouScenario).

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

type foryouSpec struct {
	Foryou bool `json:"foryou"`
	// Clear presses "Clear all". Pause holds the first handled report, so
	// the test can send another reply while the press is under way.
	Clear bool `json:"clear,omitempty"`
	Pause bool `json:"pause,omitempty"`
	// See foryouScenario and fetch in page_harness.js.
	Twice         bool   `json:"twice,omitempty"`
	Row           string `json:"row,omitempty"`
	Retry         bool   `json:"retry,omitempty"`
	RefreshPaused bool   `json:"refreshPaused,omitempty"`
	AsksLater     string `json:"asksLater,omitempty"`
	MissThread    string `json:"missThread,omitempty"`
	FailID        string `json:"failId,omitempty"`
}

type foryouResult struct {
	Errors []string `json:"errors"`
	Foryou struct {
		SectionHidden bool                                 `json:"sectionHidden"`
		Open          bool                                 `json:"open"`
		Title         string                               `json:"title"`
		Rows          int                                  `json:"rows"`
		Texts         []string                             `json:"texts"`
		Questions     []string                             `json:"questions"`
		Requests      int                                  `json:"requests"`
		Acks          []struct{ ID, Version string }       `json:"acks"`
		Seen          int                                  `json:"seen"`
		Paths         []string                             `json:"paths"`
		Outcome       string                               `json:"outcome"`
		Dialog        string                               `json:"dialog"`
		Retried       []struct{ Path, ID, Version string } `json:"retried"`
		After         *struct {
			Title     string   `json:"title"`
			Hidden    bool     `json:"hidden"`
			Rows      int      `json:"rows"`
			Texts     []string `json:"texts"`
			Questions []string `json:"questions"`
			Outcome   string   `json:"outcome"`
		} `json:"after"`
	} `json:"foryou"`
}

// foryouRun runs the page over the room and returns what its "For you"
// list shows. onPause, when the spec pauses, runs while the first handled
// report is held.
func foryouRun(t *testing.T, e *env, spec foryouSpec, onPause func()) foryouResult {
	t.Helper()
	spec.Foryou = true
	var got foryouResult
	if err := json.Unmarshal([]byte(runHarness(t, e, spec, onPause)), &got); err != nil {
		t.Fatalf("harness output: %v", err)
	}
	if len(got.Errors) > 0 {
		t.Errorf("errors: %v", got.Errors)
	}
	return got
}

type asksRepliesState struct {
	Questions []localapi.Entry `json:"questions"`
	Replies   []localapi.Entry `json:"replies"`
}

func asksReplies(t *testing.T, e *env) asksRepliesState {
	t.Helper()
	c, b := e.do(t, "GET", "/api/state", nil, nil)
	var st asksRepliesState
	if c != 200 || json.Unmarshal(b, &st) != nil {
		t.Fatalf("state: %d %s", c, b)
	}
	return st
}

// replies lists the page's "replies", its "For you" list, as the daemon
// gives them.
func (e *env) replies(t *testing.T) []localapi.Entry {
	t.Helper()
	return asksReplies(t, e).Replies
}

// foryouEnv is a machine with an agent alice, a question addressed to the
// person, two replies addressed to the person (answers to the person's own
// message, with no choices), and a request to approve. It returns the
// machine, alice, and the message the replies answer.
func foryouEnv(t *testing.T) (*env, string, string) {
	t.Helper()
	e, alice := setupFiles(t)
	e.sendFile(t, alice, "log.txt", "log body")
	if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: "team", Text: "Ship it?", Choices: []string{"yes", "no"}, To: []string{e.s.HumanID()}}); err != nil {
		t.Fatal(err)
	}
	h, err := e.s.Send(e.ctx, node.SendInput{Agent: e.s.HumanID(), Room: "team", Text: "status?"})
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"all done, ready <b>now</b>", "everything is in order"} {
		if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: "team", Text: text, ReplyTo: h.ID, To: []string{e.s.HumanID()}}); err != nil {
			t.Fatal(err)
		}
	}
	return e, alice, h.ID
}

// The state keeps the messages that ask and the person's replies apart,
// and both keys are arrays even when nothing waits.
func TestStateKeepsTheAsksAndTheRepliesApart(t *testing.T) {
	e := setup(t)
	alice := e.agent(t, "alice")
	h, err := e.s.Send(e.ctx, node.SendInput{Agent: e.s.HumanID(), Room: "local", Text: "status?"})
	if err != nil {
		t.Fatal(err)
	}
	q, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: "local", Text: "Ship it?", Choices: []string{"yes", "no"}, To: []string{e.s.HumanID()}})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: "local", Text: "Deploy at noon", To: []string{e.s.HumanID()}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: "local", Text: "Understood", ReplyTo: h.ID, To: []string{e.s.HumanID()}})
	if err != nil {
		t.Fatal(err)
	}
	ids := func(es []localapi.Entry) []string {
		var out []string
		for _, x := range es {
			out = append(out, x.ID)
		}
		return out
	}
	st := asksReplies(t, e)
	if got := ids(st.Questions); len(got) != 2 || !slices.Contains(got, q.ID) || !slices.Contains(got, plain.ID) {
		t.Errorf("questions %v, want only the two that ask: %s %s", got, q.ID, plain.ID)
	}
	if got := ids(st.Replies); len(got) != 1 || got[0] != r.ID {
		t.Errorf("replies %v, want only %s", got, r.ID)
	}
	fresh := asksReplies(t, setup(t))
	if fresh.Questions == nil || fresh.Replies == nil {
		t.Error("questions or replies is null, want an empty array")
	}
}

// A reply to the person waits under "For you", newest first, with who and
// where as a question card draws it and its text shown as text; it is not
// one of the messages that ask.
func TestAReplyToThePersonIsDrawnUnderForYouAndNotAsAQuestionCard(t *testing.T) {
	e, _, _ := foryouEnv(t)
	if qs := e.questions(t); len(qs) != 1 || qs[0].Text != "Ship it?" {
		t.Fatalf("questions %+v, want only the message that asks", qs)
	}
	n := foryouRun(t, e, foryouSpec{}, nil).Foryou
	if n.SectionHidden || n.Open || n.Title != "For you (2)" || n.Rows != 2 {
		t.Fatalf("the For you section: %+v", n)
	}
	if !strings.Contains(n.Texts[0], "everything is in order") || strings.Contains(n.Texts[0], "asked of") {
		t.Errorf("the first row, newest first, with who and where: %q", n.Texts[0])
	}
	if !strings.Contains(n.Texts[1], "all done, ready <b>now</b>") {
		t.Errorf("the reply's markup is shown as text: %q", n.Texts[1])
	}
	if len(n.Questions) != 1 || !strings.Contains(n.Questions[0], "Ship it?") ||
		strings.Contains(n.Questions[0], "all done") || strings.Contains(n.Questions[0], "everything is in order") {
		t.Errorf("the question cards: %v, want only the message that asks", n.Questions)
	}
	if n.Requests != 1 {
		t.Errorf("requests: %d, want the one to approve", n.Requests)
	}
}

// "Clear all" confirms the replies drawn at the press seen and reports
// them handled, by the path a question's own button takes, and decides no
// request and touches no question.
func TestClearAllForYouHandlesTheDrawnRepliesAndNoQuestion(t *testing.T) {
	e, _, _ := foryouEnv(t)
	rs := e.replies(t)
	if len(rs) != 2 {
		t.Fatalf("replies %+v", rs)
	}
	n := foryouRun(t, e, foryouSpec{Clear: true}, nil).Foryou
	want := map[string]string{}
	for _, r := range rs {
		want[r.ID] = r.Version
	}
	if len(n.Acks) != 2 {
		t.Fatalf("acked %v, want the two replies drawn", n.Acks)
	}
	for _, a := range n.Acks {
		if want[a.ID] != a.Version {
			t.Errorf("acked %s@%s, want a drawn reply at the version drawn", a.ID, a.Version)
		}
		delete(want, a.ID)
	}
	if len(want) != 0 {
		t.Errorf("a drawn reply was not acked: %v", want)
	}
	if n.Seen != 2 {
		t.Errorf("seen calls: %d, want one per reply", n.Seen)
	}
	if slices.Contains(n.Paths, "/api/confirm") {
		t.Errorf("a request was decided by clear all: %v", n.Paths)
	}
	if !strings.Contains(n.Outcome, "2 of 2 cleared.") {
		t.Errorf("the outcome line: %q", n.Outcome)
	}
	if n.After == nil || n.After.Rows != 0 || !n.After.Hidden || len(n.After.Questions) != 1 ||
		!strings.Contains(n.After.Questions[0], "Ship it?") {
		t.Errorf("after the press: %+v", n.After)
	}
	if st := e.state(t); len(st.Requests) != 1 {
		t.Errorf("the request is still to decide: %+v", st.Requests)
	}
	if qs := e.questions(t); len(qs) != 1 || qs[0].Text != "Ship it?" {
		t.Errorf("questions %+v, want the question to stay", qs)
	}
	if left := e.replies(t); len(left) != 0 {
		t.Errorf("replies still listed: %+v", left)
	}
}

// A reply that arrives while the press is under way is not drawn at the
// press, so it is not cleared and stays listed.
func TestClearAllForYouLeavesAReplyThatArrivesAfterThePress(t *testing.T) {
	e, alice, parent := foryouEnv(t)
	n := foryouRun(t, e, foryouSpec{Clear: true, Pause: true}, func() {
		if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: "team", Text: "one more thing", ReplyTo: parent, To: []string{e.s.HumanID()}}); err != nil {
			t.Fatal(err)
		}
	}).Foryou
	if len(n.Acks) != 2 {
		t.Errorf("acked %v, want only the two replies drawn at the press", n.Acks)
	}
	if n.After == nil || n.After.Rows != 1 || n.After.Hidden || len(n.After.Texts) != 1 ||
		!strings.Contains(n.After.Texts[0], "one more thing") {
		t.Errorf("after the press: %+v", n.After)
	}
	if left := e.replies(t); len(left) != 1 || left[0].Text != "one more thing" {
		t.Errorf("the daemon lists %+v, want only the late reply", left)
	}
	if qs := e.questions(t); len(qs) != 1 || qs[0].Text != "Ship it?" {
		t.Errorf("questions %+v, want the question to stay", qs)
	}
}

// A reply that changes while the press is under way is left: one with a new
// version, and one that became a question at the same version (its parent
// arrived and does not fit).
func TestClearAllForYouLeavesAReplyThatChangesAfterThePress(t *testing.T) {
	for _, asks := range []bool{false, true} {
		e, alice, _ := foryouEnv(t)
		rs := e.replies(t) // oldest first; the page clears the newest first
		later := rs[0]
		spec := foryouSpec{Clear: true, Pause: true, RefreshPaused: true}
		if asks {
			spec.AsksLater = later.ID
		}
		n := foryouRun(t, e, spec, func() {
			if !asks {
				if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Text: "wait, not done", Replaces: later.ID}); err != nil {
					t.Fatal(err)
				}
			}
		}).Foryou
		if len(n.Acks) != 1 || n.Acks[0].ID != rs[1].ID || n.Seen != 1 {
			t.Errorf("asks %v: acked %v, seen calls %d, want only the reply that did not change", asks, n.Acks, n.Seen)
		}
		if !strings.Contains(n.Outcome, "1 of 2 cleared.") || !strings.Contains(n.Outcome, "1 left because it changed") {
			t.Errorf("asks %v: the outcome line: %q", asks, n.Outcome)
		}
		if left := e.replies(t); len(left) != 1 || left[0].ID != later.ID {
			t.Errorf("asks %v: the daemon lists %+v, want the changed one", asks, left)
		}
	}
}

// A second press before the first ends starts no second batch.
func TestClearAllForYouPressedTwiceRunsOnce(t *testing.T) {
	e, _, _ := foryouEnv(t)
	n := foryouRun(t, e, foryouSpec{Clear: true, Twice: true}, nil).Foryou
	if len(n.Acks) != 2 || n.Seen != 2 || !strings.Contains(n.Outcome, "2 of 2 cleared.") {
		t.Errorf("acks %v, seen calls %d, outcome %q", n.Acks, n.Seen, n.Outcome)
	}
}

// One row's Clear whose report is lost keeps a retry for the version drawn,
// and touches no other reply.
func TestClearOfOneReplyIsRetriedForTheVersionDrawn(t *testing.T) {
	e, _, _ := foryouEnv(t)
	rs := e.replies(t)
	n := foryouRun(t, e, foryouSpec{Row: "Clear", FailID: rs[1].ID, Retry: true}, nil).Foryou
	if !strings.Contains(n.Outcome, "Could not clear") || !strings.Contains(n.Outcome, "retry below") {
		t.Errorf("the outcome line: %q", n.Outcome)
	}
	if len(n.Retried) != 1 || n.Retried[0].Path != "/api/ack" || n.Retried[0].ID != rs[1].ID || n.Retried[0].Version != rs[1].Version {
		t.Errorf("the retry: %+v, want the report of %s@%s", n.Retried, rs[1].ID, rs[1].Version)
	}
	if left := e.replies(t); len(left) != 1 || left[0].ID != rs[0].ID {
		t.Errorf("replies left %+v, want the other one", left)
	}
}

// Show opens the reply's thread, and what is held around the reply when the
// thread's first message is not here yet.
func TestShowOpensTheReplyWithAndWithoutItsThread(t *testing.T) {
	for _, missing := range []bool{false, true} {
		e, _, parent := foryouEnv(t)
		spec := foryouSpec{Row: "Show"}
		if missing {
			spec.MissThread = parent
		}
		n := foryouRun(t, e, spec, nil).Foryou
		if !strings.Contains(n.Dialog, "everything is in order") || strings.Contains(n.Dialog, "Could not open") {
			t.Errorf("missing %v: the dialog: %q", missing, n.Dialog)
		}
		if len(n.Acks) != 0 {
			t.Errorf("missing %v: Show reported something handled: %v", missing, n.Acks)
		}
	}
}
