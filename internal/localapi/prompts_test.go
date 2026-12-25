package localapi

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/prompts"
	"github.com/wallter/a2p2/internal/prompts/promptstest"
	"github.com/wallter/a2p2/internal/remote"
)

const secretCommand = "deploy --token zq7private"

// approver asks as a computer that has these rights.
func approver(m *machine, b *prompts.Board, may ...remote.Right) remote.Serve {
	h := RemoteHost(m.s, "t", b)
	h.Rights = func(context.Context, string) ([]remote.Right, error) { return may, nil }
	return remote.NewServe(h)
}

func TestAPromptIsAnsweredOnceFromElsewhereAndTheLogHasNoText(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	b, p := promptstest.Board(t)
	serve := approver(a, b, remote.See, remote.Approve)
	for i, c := range []struct {
		verdict prompts.Verdict
		result  string
	}{{prompts.Once, "allowed once"}, {prompts.Deny, "denied"}} {
		id := []string{"p1", "p2"}[i]
		p.Ask(promptstest.Bash(id, secretCommand))
		st, _ := ask[RemoteStatus](t, serve, elsewhere, "status", "", nil)
		list, bad := ask[PromptsResp](t, serve, elsewhere, "prompts", "", nil)
		if bad != "" || st.Prompts == "" || len(list.Prompts) != 1 || list.Prompts[0].Text != secretCommand || !list.Prompts[0].Whole {
			t.Fatalf("%+v %+v %s", st, list, bad)
		}
		card := list.Prompts[0]
		answer := args{"id": card.ID, "hash": card.Hash, "verdict": c.verdict}
		if out, bad := ask[PromptAnswered](t, serve, elsewhere, "answer", "", answer); bad != "" || out.Outcome != prompts.Done {
			t.Fatalf("%+v %s", out, bad)
		}
		if out, bad := ask[PromptAnswered](t, serve, elsewhere, "answer", "", answer); bad != "" || out.Outcome != prompts.Already {
			t.Fatalf("a second time: %+v %s", out, bad)
		}
		log := call[RemoteLogResp](t, a.c, "remote/log", Empty{})
		if len(log.Lines) == 0 || log.Lines[0].Op != "answer" || log.Lines[0].About != "claude session work" {
			t.Fatalf("log %+v", log)
		}
		if !slices.ContainsFunc(log.Lines, func(l RemoteLogLine) bool { return l.Result == c.result && l.ID == elsewhere }) {
			t.Fatalf("no line %q: %+v", c.result, log)
		}
		if text, _ := json.Marshal(log); strings.Contains(string(text), "zq7private") {
			t.Fatalf("the log holds the text: %s", text)
		}
	}
	if want := []string{"p1 once", "p2 deny"}; !slices.Equal(p.Answers(), want) {
		t.Fatalf("the program was told %v, want %v", p.Answers(), want)
	}
}

func TestTheLogClaimsNoEffectThatIsNotKnown(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	b, p := promptstest.Board(t)
	p.As(prompts.Given)
	serve := approver(a, b, remote.See, remote.Approve)
	for verdict, result := range map[prompts.Verdict]string{prompts.Once: "allowed once, effect not seen", prompts.Deny: "denied, effect not seen"} {
		p.Ask(promptstest.Bash("p "+result, "make"))
		card := PromptsOf(b).Prompts[0]
		if out, bad := ask[PromptAnswered](t, serve, elsewhere, "answer", "", args{"id": card.ID, "hash": card.Hash, "verdict": verdict}); bad != "" || out.Outcome != prompts.Given {
			t.Fatalf("%+v %s", out, bad)
		}
		if log := call[RemoteLogResp](t, a.c, "remote/log", Empty{}); !slices.ContainsFunc(log.Lines, func(l RemoteLogLine) bool { return l.Result == result }) {
			t.Errorf("no line %q: %+v", result, log)
		}
	}
}

func TestAnAnswerThatDoesNotFitThePromptIsRefused(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	b, p := promptstest.Board(t)
	serve := approver(a, b, remote.See, remote.Approve)
	p.Ask(promptstest.Bash("p1", "first"))
	old := PromptsOf(b).Prompts[0]
	partly := promptstest.Bash("p2", "half of")
	partly.Whole = false
	p.Ask(promptstest.Bash("p1", "second"), partly)
	now := PromptsOf(b).Prompts
	slices.SortFunc(now, func(x, y prompts.Card) int { return -strings.Compare(x.Text, y.Text) })
	one, two := now[0].ID, now[1].ID
	if one != old.ID {
		t.Fatal("the test needs the same prompt with another text")
	}
	for what, in := range map[string]args{
		"the hash of another text": {"id": one, "hash": old.Hash, "verdict": "once"},
		"no hash":                  {"id": one, "verdict": "once"},
		"always":                   {"id": one, "hash": now[0].Hash, "verdict": "always"},
		"no verdict":               {"id": one, "hash": now[0].Hash},
		"allow what is cut":        {"id": two, "hash": now[1].Hash, "verdict": "once"},
		"another input":            {"id": one, "hash": now[0].Hash, "verdict": "once", "input": "x"},
		"several":                  {"id": []string{one, two}, "hash": now[0].Hash, "verdict": "once"},
	} {
		if _, bad := ask[PromptAnswered](t, serve, elsewhere, "answer", "", in); bad == "" || strings.Contains(bad, "second") || strings.Contains(bad, "half of") {
			t.Errorf("%s: %q", what, bad)
		}
	}
	if out, _ := ask[PromptAnswered](t, serve, elsewhere, "answer", "", args{"id": "p9", "hash": "x", "verdict": "once"}); out.Outcome != prompts.Gone {
		t.Errorf("an unknown prompt: %+v", out)
	}
	if got := p.Answers(); len(got) != 0 {
		t.Fatalf("the program was told %v", got)
	}
}

func TestWithoutTheRightNothingOfAPromptIsSeen(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	b, p := promptstest.Board(t)
	p.Ask(promptstest.Bash("p1", secretCommand))
	serve := approver(a, b, remote.See, remote.Write)
	if st, _ := ask[RemoteStatus](t, serve, elsewhere, "status", "", nil); st.Prompts != "" {
		t.Errorf("status says %q", st.Prompts)
	}
	for op, in := range map[string]args{"prompts": nil, "answer": {"id": PromptsOf(b).Prompts[0].ID, "hash": PromptsOf(b).Prompts[0].Hash, "verdict": "once"}} {
		if _, bad := ask[json.RawMessage](t, serve, elsewhere, op, "k", in); !strings.HasPrefix(bad, remote.CodeNotAllowed) {
			t.Errorf("%s: %q", op, bad)
		}
	}
	if len(p.Answers()) != 0 {
		t.Fatal("answered")
	}
}

// An agent, a bot or a script reaches this computer by the local API. It can ask
// for an answer there, as the hook does, and not give one.
func TestNoLocalCallShowsOrAnswersAPrompt(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	for name := range Calls(a.s, Info{}) {
		if strings.Contains(name, "answer") || strings.Contains(name, "prompt") && name != "prompt/ask" {
			t.Errorf("the local API has %s", name)
		}
	}
	if out := call[PromptAskResp](t, a.c, "prompt/ask", args{"session": "s", "tool": "Bash", "input": args{"command": "x"}}); out.Verdict != "" {
		t.Errorf("%+v", out)
	}
}

func TestALongListOfPromptsFitsAnAnswer(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	b, p := promptstest.Board(t)
	var ps []prompts.Prompt
	for i := range 30 {
		ps = append(ps, promptstest.Bash(string(rune('A'+i)), strings.Repeat("\x01", prompts.MaxText)))
	}
	p.Ask(ps...)
	list, bad := ask[PromptsResp](t, approver(a, b, remote.See, remote.Approve), elsewhere, "prompts", "", nil)
	if bad != "" || !list.More || len(list.Prompts) == 0 {
		t.Fatalf("%d prompts, more %v, %s", len(list.Prompts), list.More, bad)
	}
}
