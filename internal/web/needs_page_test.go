package web

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

// "Mark all handled without replying" on the page's "Needs you" list: the
// button beside "Questions" handles the messages
// drawn at the press, by the same path as the single button, and nothing
// else. The page's script runs in node against the real handler
// (testdata/page_harness.js, needsScenario).

type needsSpec struct {
	BadReceipt string `json:"badReceipt,omitempty"`
	Draft      string `json:"draft,omitempty"`
	Replying   string `json:"replying,omitempty"`
	FailID     string `json:"failId,omitempty"`
	Pause      bool   `json:"pause,omitempty"`
	Keys       string `json:"keys,omitempty"`
	// FailSend: the held reply is refused by the daemon. ReleaseOnPause: it
	// ends while the press waits at its first report. Retry: the retry
	// button of the first message left with one is pressed.
	FailSend       bool `json:"failSend,omitempty"`
	ReleaseOnPause bool `json:"releaseOnPause,omitempty"`
	Retry          bool `json:"retry,omitempty"`
	// FailTimes: the report of FailID fails this many times (default 1), like
	// a dropped connection; RefuseID: the daemon refuses it for good.
	FailTimes int    `json:"failTimes,omitempty"`
	RefuseID  string `json:"refuseId,omitempty"`
	// LoseSeen changes the first Seen response. StaleRetry reports another version.
	OldState           bool   `json:"oldState,omitempty"`
	PauseSeen          bool   `json:"pauseSeen,omitempty"`
	LoseSeen           string `json:"loseSeen,omitempty"`
	StaleRetry         bool   `json:"staleRetry,omitempty"`
	PauseBeforeRefresh bool   `json:"pauseBeforeRefresh,omitempty"`
}

type needsResult struct {
	Errors []string `json:"errors"`
	Needs  struct {
		Before struct {
			Title    bool     `json:"title"`
			Button   bool     `json:"button"`
			Label    string   `json:"label"`
			Note     string   `json:"note"`
			Cards    []string `json:"cards"`
			Requests int      `json:"requests"`
		} `json:"before"`
		Acks  []struct{ ID, Version string } `json:"acks"`
		Paths []string                       `json:"paths"`
		Keys  *struct {
			Tag    string     `json:"tag"`
			Draft  string     `json:"draft"`
			Sent   [][]string `json:"sent"`
			Height string     `json:"height"`
			After  []string   `json:"after"`
		} `json:"keys"`
		OutcomeAtEnd string   `json:"outcomeAtEnd"`
		RetryRows    []string `json:"retryRows"`
		AfterRefresh struct {
			Outcome string   `json:"outcome"`
			Retries []string `json:"retries"`
		} `json:"afterRefresh"`
		Retried struct {
			Acks    []struct{ ID, Version string } `json:"acks"`
			Rows    int                            `json:"rows"`
			Outcome string                         `json:"outcome"`
		} `json:"retried"`
		DuringSeen *struct {
			Rows int `json:"rows"`
			Acks int `json:"acks"`
		} `json:"duringSeen"`
		AcksBeforeRelese int `json:"acksBeforeRelease"`
		After            struct {
			Cards    []string `json:"cards"`
			Outcome  string   `json:"outcome"`
			Button   bool     `json:"button"`
			Requests int      `json:"requests"`
			Errors   []string `json:"errors"`
		} `json:"after"`
	} `json:"needs"`
}

// runHarness has the page's script (static/app.js) run in node against the
// real handler with spec (as NEEDS_SPEC) over room, and returns the harness's
// last output line. onPause, when the spec pauses, runs while the press is
// held. It needs node on PATH; without it the test is skipped, unless
// A2P2_REQUIRE_NODE is set.
func runHarness(t *testing.T, e *env, spec any, onPause func()) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("not run on Windows: the harness has not been tried there")
	}
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("A2P2_REQUIRE_NODE") != "" {
			t.Fatal("A2P2_REQUIRE_NODE is set and node is not on PATH")
		}
		t.Skip("node is not on PATH: the page script was not run (make web-js reports this too)")
	}
	room := ""
	for _, r := range e.state(t).Status.Rooms {
		if r.Label == "team" {
			room = r.ID
		}
	}
	b, _ := json.Marshal(spec)
	cmd := exec.Command(nodeBin, "testdata/page_harness.js", "static/index.html", "static/app.js", e.srv.URL, "c="+e.ss.Code(), room)
	cmd.Env = append(os.Environ(), "NEEDS_SPEC="+string(b))
	in, _ := cmd.StdinPipe()
	outp, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	rd := bufio.NewReaderSize(outp, 1<<20)
	var last string
	for {
		line, err := rd.ReadString('\n')
		if strings.TrimSpace(line) == "PAUSE" {
			if onPause != nil {
				onPause()
			}
			io.WriteString(in, "go\n")
			continue
		}
		if strings.TrimSpace(line) != "" {
			last = line
		}
		if err != nil {
			break
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("node: %v\n%s", err, last)
	}
	return last
}

// needsRun has the page press the button over the room's questions and
// returns what it drew. onPause, when the spec pauses, runs while the first
// handled report is held.
func needsRun(t *testing.T, e *env, spec needsSpec, onPause func()) needsResult {
	t.Helper()
	var got needsResult
	if err := json.Unmarshal([]byte(runHarness(t, e, spec, onPause)), &got); err != nil {
		t.Fatalf("harness output: %v", err)
	}
	if len(got.Errors) > 0 {
		t.Errorf("errors: %v", got.Errors)
	}
	return got
}

// needsEnv is a machine with an agent alice and the person's list holding
// three messages addressed to the person, and a request to approve.
func needsEnv(t *testing.T) (*env, string) {
	t.Helper()
	e, alice := setupFiles(t)
	e.sendFile(t, alice, "log.txt", "log body")
	for _, text := range []string{"first question", "second question", "third question"} {
		if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: "team", Text: text, To: []string{e.s.HumanID()}}); err != nil {
			t.Fatal(err)
		}
	}
	return e, alice
}

func (r needsResult) acked() []string {
	out := []string{}
	for _, a := range r.Needs.Acks {
		out = append(out, a.ID+"@"+a.Version)
	}
	return out
}

func TestMarkAllHandledHandlesExactlyTheMessagesDrawnAndNeverARequest(t *testing.T) {
	e, _ := needsEnv(t)
	qs := e.questions(t)
	if len(qs) != 3 {
		t.Fatalf("questions %+v", qs)
	}
	got := needsRun(t, e, needsSpec{}, nil)
	b := got.Needs.Before
	if b.Button || b.Label != "Mark all handled without replying" || len(b.Cards) != 3 || b.Requests != 1 {
		t.Fatalf("before the press: %+v", b)
	}
	if !strings.Contains(b.Note, "approves nothing") || !strings.Contains(b.Note, "addressed to you") {
		t.Errorf("the sentence under the heading: %q", b.Note)
	}
	want := []string{}
	for _, q := range qs {
		want = append(want, q.ID+"@"+q.Version)
	}
	have := got.acked()
	slices.Sort(want)
	slices.Sort(have)
	if !slices.Equal(want, have) {
		t.Errorf("handled %v, drawn %v", have, want)
	}
	if slices.Contains(got.Needs.Paths, "/api/confirm") {
		t.Errorf("a request was decided by mark all: %v", got.Needs.Paths)
	}
	a := got.Needs.After
	if len(a.Cards) != 0 || a.Requests != 1 || !a.Button {
		t.Errorf("after the press: %+v (the request stays, the button goes)", a)
	}
	if st := e.state(t); len(st.Requests) != 1 {
		t.Errorf("the request is still to decide: %+v", st.Requests)
	}
	if left := e.questions(t); len(left) != 0 {
		t.Errorf("questions still listed: %+v", left)
	}
}

func TestMarkAllHandledLeavesAMessageThatArrivesAfterThePress(t *testing.T) {
	e, alice := needsEnv(t)
	got := needsRun(t, e, needsSpec{Pause: true}, func() {
		if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: "team", Text: "late question", To: []string{e.s.HumanID()}}); err != nil {
			t.Fatal(err)
		}
	})
	if len(got.Needs.Acks) != 3 {
		t.Errorf("handled %v, want the three drawn at the press", got.acked())
	}
	if c := got.Needs.After.Cards; len(c) != 1 || c[0] != "late question" {
		t.Errorf("after the press the list holds %q, want only the late question", c)
	}
	if q := e.questions(t); len(q) != 1 || q[0].Text != "late question" {
		t.Errorf("the daemon lists %+v", q)
	}
}

func TestMarkAllHandledKeepsADraftReplyAndSaysSo(t *testing.T) {
	e, _ := needsEnv(t)
	got := needsRun(t, e, needsSpec{Draft: "second question"}, nil)
	if len(got.Needs.Acks) != 2 {
		t.Errorf("handled %v, want two (not the one with a draft)", got.acked())
	}
	if c := got.Needs.After.Cards; len(c) != 1 || c[0] != "second question" {
		t.Errorf("the list holds %q, want the one with the draft", c)
	}
	if o := got.Needs.After.Outcome; !strings.Contains(o, "draft") || !strings.Contains(o, "2") {
		t.Errorf("the outcome line does not say a draft was left: %q", o)
	}
}

func TestMarkAllHandledLeavesAMessageWhoseReplyIsInProgress(t *testing.T) {
	e, _ := needsEnv(t)
	got := needsRun(t, e, needsSpec{Replying: "third question"}, nil)
	if got.Needs.AcksBeforeRelese != 2 {
		t.Errorf("handled %d before the reply ended, want 2: %v", got.Needs.AcksBeforeRelese, got.acked())
	}
	if len(got.Needs.Acks) != 2 {
		t.Errorf("calls to mark handled during the press: %v", got.acked())
	}
	if c := got.Needs.After.Cards; len(c) != 0 {
		t.Errorf("after the reply ended the list holds %q: the reply handles its own message", c)
	}
	if !strings.Contains(got.Needs.After.Outcome, "reply is being sent") {
		t.Errorf("the outcome line does not say a reply was left: %q", got.Needs.After.Outcome)
	}
}

func TestMarkAllHandledOneFailureNamesTheMessageKeepsItAfterARefreshAndCanBeRetried(t *testing.T) {
	e, _ := needsEnv(t)
	qs := e.questions(t)
	got := needsRun(t, e, needsSpec{FailID: qs[1].ID, Retry: true}, nil)
	// The report of the middle one is refused by the daemon (after its text
	// was confirmed seen, so it has left the list); the other two are still
	// reported.
	if len(got.Needs.Acks) != 3 {
		t.Errorf("tried %v, want all three", got.acked())
	}
	n := got.Needs
	for _, o := range []string{n.OutcomeAtEnd, n.AfterRefresh.Outcome} {
		if !strings.Contains(o, "2 of 3 marked handled") || !strings.Contains(o, `Not handled: alice@`) || !strings.Contains(o, `"second question"`) {
			t.Errorf("the outcome line does not say which message failed: %q", o)
		}
	}
	if len(n.RetryRows) != 1 || len(n.AfterRefresh.Retries) != 1 || !strings.Contains(n.AfterRefresh.Retries[0], "second question") || !strings.Contains(n.AfterRefresh.Retries[0], "Retry") {
		t.Errorf("the failed message is not offered again, or not after a refresh: %q, %q", n.RetryRows, n.AfterRefresh.Retries)
	}
	if len(n.Retried.Acks) != 1 || n.Retried.Acks[0].ID != qs[1].ID || n.Retried.Acks[0].Version != qs[1].Version || n.Retried.Rows != 0 {
		t.Errorf("the retry: %+v, want one report of %s at %s and no row left", n.Retried, qs[1].ID, qs[1].Version)
	}
	if st := e.state(t); len(st.Requests) != 1 {
		t.Errorf("requests %+v", st.Requests)
	}
}

func TestMarkAllHandledOnAPausedBatchLeavesAnEditedQuestionAndALateOne(t *testing.T) {
	e, alice := needsEnv(t)
	qs := e.questions(t)
	got := needsRun(t, e, needsSpec{Pause: true}, func() {
		if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: "team", Text: "second question, edited", Replaces: qs[1].ID}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: "team", Text: "late question", To: []string{e.s.HumanID()}}); err != nil {
			t.Fatal(err)
		}
	})
	left := map[string]bool{}
	for _, q := range e.questions(t) {
		left[q.Text] = true
	}
	if !left["late question"] || !left["second question, edited"] || left["first question"] || left["third question"] {
		t.Errorf("the daemon still lists %v: want the late and the edited one, and not the other two", left)
	}
	for _, a := range got.Needs.Acks {
		if a.ID == qs[1].ID && a.Version == qs[1].Version {
			// A report of the old version is sent only to be refused; the edited text must not count as handled.
			t.Logf("the page sent the old version's report; the daemon refuses it")
		}
	}
	if o := got.Needs.After.Outcome; !strings.Contains(o, "second question") && !strings.Contains(o, "changed") {
		t.Errorf("the outcome line does not mention the edited question: %q", o)
	}
}

func TestMarkAllHandledLeavesACardWhoseReplyFailsBeforeItsTurn(t *testing.T) {
	e, _ := needsEnv(t)
	got := needsRun(t, e, needsSpec{Replying: "third question", Pause: true, ReleaseOnPause: true, FailSend: true}, nil)
	if len(got.Needs.Acks) != 2 {
		t.Errorf("handled %v, want the first two; the third had a reply under way at the press", got.acked())
	}
	left := e.questions(t)
	if len(left) != 1 || left[0].Text != "third question" {
		t.Errorf("the daemon lists %+v, want only the third, whose reply failed and which was not marked handled", left)
	}
	if o := got.Needs.After.Outcome; !strings.Contains(o, "reply is being sent") {
		t.Errorf("the outcome line: %q", o)
	}
}

func TestTheReplyBoxOfAQuestionCardIsATextareaThatEnterSendsAndShiftEnterBreaks(t *testing.T) {
	e, _ := needsEnv(t)
	got := needsRun(t, e, needsSpec{Keys: "first question"}, nil)
	k := got.Needs.Keys
	if k == nil || k.Tag != "TEXTAREA" {
		t.Fatalf("the reply box: %+v, want a textarea", k)
	}
	if len(k.Sent) != 3 || len(k.Sent[0]) != 0 || len(k.Sent[1]) != 0 || len(k.Sent[2]) != 1 || k.Sent[2][0] != "line one\nline two" {
		t.Errorf("sent after Shift+Enter, Enter while composing, Enter: %q; want nothing, nothing, the two lines", k.Sent)
	}
	if !slices.Equal(got.Needs.Paths, []string{"/api/send", "/api/seen", "/api/ack"}) || slices.Contains(k.After, "first question") {
		t.Errorf("confirmed reply: posts %v, remaining questions %v", got.Needs.Paths, k.After)
	}
	if k.Height != "123px" {
		t.Errorf("the box did not grow with its text: height %q", k.Height)
	}
}

func TestQuestionWaitsForAMatchingSendReceipt(t *testing.T) {
	for _, mode := range []string{"truncated", "missing", "short", "invalid", "uppercase", "room", "refused"} {
		t.Run(mode, func(t *testing.T) {
			e, _ := needsEnv(t)
			spec := needsSpec{Keys: "first question", BadReceipt: mode}
			want := "Reply unconfirmed"
			if mode == "refused" {
				spec.BadReceipt, spec.FailSend = "", true
				want = "Reply refused"
			}
			n := needsRun(t, e, spec, nil).Needs
			if n.Keys == nil {
				t.Fatal("missing question card")
			}
			if n.Keys.Draft != "line one\nline two" {
				t.Errorf("reply draft changed: %q", n.Keys.Draft)
			}
			if !slices.Equal(n.Paths, []string{"/api/send"}) || !strings.Contains(n.OutcomeAtEnd, want) || !slices.Contains(n.Keys.After, "first question") {
				t.Fatalf("posts %v, notice %q, remaining questions %v", n.Paths, n.OutcomeAtEnd, n.Keys.After)
			}
		})
	}
}

func TestMarkAllHandledSeenCommittedButItsAnswerLostKeepsARetry(t *testing.T) {
	e, _ := needsEnv(t)
	qs := e.questions(t)
	got := needsRun(t, e, needsSpec{LoseSeen: "after", Retry: true}, nil)
	n := got.Needs
	if len(n.AfterRefresh.Retries) != 1 || !strings.Contains(n.AfterRefresh.Retries[0], "first question") {
		t.Fatalf("the question whose Seen answer was lost has left the list with no retry: %q", n.AfterRefresh.Retries)
	}
	if len(n.Retried.Acks) != 1 || n.Retried.Acks[0].ID != qs[0].ID || n.Retried.Rows != 0 {
		t.Errorf("the retry: %+v", n.Retried)
	}
}

func TestMarkAllHandledSeenLostBeforeTheDaemonGotItLeavesTheCardAsTheRetry(t *testing.T) {
	e, _ := needsEnv(t)
	got := needsRun(t, e, needsSpec{LoseSeen: "before"}, nil)
	n := got.Needs
	if len(n.AfterRefresh.Retries) != 0 {
		t.Errorf("the question is still listed, so its card is the retry; a row is drawn too: %q", n.AfterRefresh.Retries)
	}
	if left := e.questions(t); len(left) != 1 || left[0].Text != "first question" {
		t.Errorf("the daemon lists %+v, want only the first", left)
	}
}

func TestMarkAllHandledARetryIsDroppedWhenTheQuestionWasEditedMeanwhile(t *testing.T) {
	e, alice := needsEnv(t)
	qs := e.questions(t)
	got := needsRun(t, e, needsSpec{FailID: qs[1].ID, PauseBeforeRefresh: true}, func() {
		if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: "team", Text: "second question, edited", Replaces: qs[1].ID}); err != nil {
			t.Fatal(err)
		}
	})
	if len(got.Needs.RetryRows) != 1 {
		t.Fatalf("no retry offered before the edit: %q", got.Needs.RetryRows)
	}
	if len(got.Needs.AfterRefresh.Retries) != 0 {
		t.Errorf("a newer version is listed, so the old version's retry must go: %q", got.Needs.AfterRefresh.Retries)
	}
}

func TestMarkAllHandledARefusedForGoodReportIsSaidOnceAndNotOffered(t *testing.T) {
	e, _ := needsEnv(t)
	qs := e.questions(t)
	got := needsRun(t, e, needsSpec{RefuseID: qs[1].ID}, nil)
	if o := got.Needs.OutcomeAtEnd; strings.Count(o, "refused for good") != 1 {
		t.Errorf("the outcome line: %q", o)
	}
	if len(got.Needs.RetryRows) != 0 || len(got.Needs.AfterRefresh.Retries) != 0 {
		t.Errorf("a refusal that cannot pass is offered again: %q", got.Needs.RetryRows)
	}
	// A retry of a version the daemon will refuse is dropped when it is.
	e, _ = needsEnv(t)
	qs = e.questions(t)
	got = needsRun(t, e, needsSpec{FailID: qs[1].ID, Retry: true, StaleRetry: true}, nil)
	if got.Needs.Retried.Rows != 0 || !strings.Contains(got.Needs.Retried.Outcome, "refused for good") {
		t.Errorf("a retry refused for good: %+v", got.Needs.Retried)
	}
}

func TestMarkAllHandledARetryThatFailsAgainStaysAndSaysSo(t *testing.T) {
	e, _ := needsEnv(t)
	qs := e.questions(t)
	got := needsRun(t, e, needsSpec{FailID: qs[1].ID, FailTimes: 2, Retry: true}, nil)
	r := got.Needs.Retried
	if r.Rows != 1 || !strings.HasPrefix(r.Outcome, "Could not mark") || !strings.Contains(r.Outcome, "second question") {
		t.Errorf("a retry that failed again: %+v", r)
	}
}

// Requirements: A3, D5
func TestMarkAllHandledOldStateCannotDropAFailedReport(t *testing.T) {
	e, _ := needsEnv(t)
	first := e.questions(t)[0]
	n := needsRun(t, e, needsSpec{OldState: true, FailID: first.ID, Retry: true}, nil).Needs
	if len(n.AfterRefresh.Retries) != 1 || len(n.Retried.Acks) != 1 || n.Retried.Acks[0].ID != first.ID || n.Retried.Rows != 0 {
		t.Fatalf("after the old state and a fresh one: %+v, retry %+v", n.AfterRefresh, n.Retried)
	}
}

// Requirements: A3, D5
func TestMarkAllHandledIncompleteSeenKeepsAUsableRetry(t *testing.T) {
	for _, how := range []string{"truncated", "missing ok"} {
		t.Run(how, func(t *testing.T) {
			e, _ := needsEnv(t)
			first := e.questions(t)[0]
			n := needsRun(t, e, needsSpec{LoseSeen: how, Retry: true}, nil).Needs
			if len(n.Acks) != 2 || len(n.AfterRefresh.Retries) != 1 || len(n.Retried.Acks) != 1 ||
				n.Retried.Acks[0].ID != first.ID || n.Retried.Acks[0].Version != first.Version || n.Retried.Rows != 0 {
				t.Fatalf("reports %v, after refresh %+v, retry %+v", n.Acks, n.AfterRefresh, n.Retried)
			}
		})
	}
}

// Requirements: A3, D5
func TestMarkAllHandledNoRetryOrReportWhileSeenWaits(t *testing.T) {
	e, _ := needsEnv(t)
	n := needsRun(t, e, needsSpec{PauseSeen: true}, nil).Needs
	if n.DuringSeen == nil || n.DuringSeen.Rows != 0 || n.DuringSeen.Acks != 0 || len(n.Acks) != 3 {
		t.Fatalf("during Seen %+v, all reports %v", n.DuringSeen, n.Acks)
	}
}
