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
// button beside "Messages that ask you (not requests)" handles the messages
// drawn at the press, by the same path as the single button, and nothing
// else. The page's script runs in node against the real handler
// (testdata/page_harness.js, needsScenario).

type needsSpec struct {
	Draft    string `json:"draft,omitempty"`
	Replying string `json:"replying,omitempty"`
	FailID   string `json:"failId,omitempty"`
	Pause    bool   `json:"pause,omitempty"`
	Keys     string `json:"keys,omitempty"`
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
			Sent   [][]string `json:"sent"`
			Height string     `json:"height"`
			After  []string   `json:"after"`
		} `json:"keys"`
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

// needsRun has the page press the button over the room's questions and
// returns what it drew. onPause, when the spec pauses, runs while the first
// handled report is held.
func needsRun(t *testing.T, e *env, spec needsSpec, onPause func()) needsResult {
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
	var got needsResult
	if err := json.Unmarshal([]byte(last), &got); err != nil {
		t.Fatalf("harness output %q: %v", last, err)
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

func TestMarkAllHandledOneFailureDoesNotStopTheRest(t *testing.T) {
	e, _ := needsEnv(t)
	qs := e.questions(t)
	got := needsRun(t, e, needsSpec{FailID: qs[1].ID}, nil)
	// The report of the middle one is refused by the daemon; the report
	// of the other two is still made.
	if len(got.Needs.Acks) != 3 {
		t.Errorf("tried %v, want all three", got.acked())
	}
	if o := got.Needs.After.Outcome; !strings.Contains(o, "2 of 3 marked handled") || !strings.Contains(o, "1 failed") {
		t.Errorf("the outcome line does not show the failure: %q", o)
	}
	if st := e.state(t); len(st.Requests) != 1 {
		t.Errorf("requests %+v", st.Requests)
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
	if k.Height != "123px" {
		t.Errorf("the box did not grow with its text: height %q", k.Height)
	}
}
