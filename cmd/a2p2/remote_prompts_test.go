package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/prompts"
	"github.com/wallter/a2p2/internal/prompts/promptstest"
	"github.com/wallter/a2p2/internal/remote"
)

type linkTo struct{ serve remote.Serve }

func (l linkTo) Call(ctx context.Context, _ string, q remote.Request) (remote.Reply, error) {
	return l.serve(ctx, "here", q), nil
}

// besideStudio is a daemon that can see and approve at the computer studio.
func besideStudio(t *testing.T) (*daemonForCLI, *promptstest.Program) {
	t.Helper()
	board, p := promptstest.Board(t)
	h := localapi.RemoteHost(newDaemonForCLI(t).s, "t", board)
	h.Rights = func(context.Context, string) ([]remote.Right, error) {
		return []remote.Right{remote.See, remote.Approve}, nil
	}
	others := remote.NewComputers(t.Context(), strings.Repeat("a", 64), linkTo{remote.NewServe(h)}, func() []remote.Known {
		return []remote.Known{{ID: strings.Repeat("b", 64), Name: "studio"}}
	})
	return newDaemonForCLIInfo(t, nil, localapi.Info{Version: "t", Computers: others}), p
}

// anotherStudio is a Link that hands out what it likes, and notes whom it was asked for.
type anotherStudio struct {
	asked  []string
	result func(op string) string
}

func (l *anotherStudio) Call(_ context.Context, id string, q remote.Request) (remote.Reply, error) {
	l.asked = append(l.asked, id[:1]+" "+q.Op)
	return remote.Reply{Result: json.RawMessage(l.result(q.Op))}, nil
}

func besideAnother(t *testing.T, l *anotherStudio, known func() []remote.Known) *daemonForCLI {
	t.Helper()
	return newDaemonForCLIInfo(t, nil, localapi.Info{Version: "t", Computers: remote.NewComputers(t.Context(), strings.Repeat("a", 64), l, known)})
}

// answerCommand is the first command to answer that a2p2 remote shows, after "remote".
func answerCommand(t *testing.T, out string) []string {
	t.Helper()
	_, cmd, ok := strings.Cut(out, "a2p2 remote ")
	args := strings.Fields(cmd)
	if !ok || len(args) < 3 || args[0] != "answer" {
		t.Fatalf("no command to answer in\n%s", out)
	}
	return args[:3]
}

func cardsThere(ids ...string) string {
	r := localapi.PromptsResp{}
	for _, id := range ids {
		c := prompts.Card{Prompt: promptstest.Bash("p", "make"), Hash: "h"}
		c.ID = id
		r.Prompts = append(r.Prompts, c)
	}
	b, _ := json.Marshal(r)
	return string(b)
}

func TestAnIDThatIsNoneOfAPromptIsNeitherPrintedNorAnswered(t *testing.T) {
	inShell(t, nil)
	good, bad := strings.Repeat("G", 26), "\x1b[2JAAAA"+strings.Repeat("B", 18)
	l := &anotherStudio{result: func(op string) string {
		if op == "status" {
			return `{"node":"` + strings.Repeat("b", 64) + `","may":["see","approve"]}`
		}
		return cardsThere(bad, good)
	}}
	d := besideAnother(t, l, func() []remote.Known { return []remote.Known{{ID: strings.Repeat("b", 64), Name: "studio"}} })
	out, _, err := d.run(t, true, "", "remote")
	if err != nil || strings.Contains(out, "\x1b") || strings.Contains(out, "AAAA") || !strings.Contains(out, "GGGGGGGG") || !strings.Contains(out, "1 more") {
		t.Errorf("%q %v", out, err)
	}
	if out, _, err := d.run(t, true, "yes\n", "remote", "answer", "studio", "\x1b[2JAAAA"); err == nil || strings.Contains(out, "\x1b") {
		t.Errorf("%q %v", out, err)
	}
	if slices.Contains(l.asked, "b answer") {
		t.Error("it was answered")
	}
}

// While the person reads, the computer leaves and another one takes its name.
func TestAnAnswerGoesToTheComputerWhosePromptWasShown(t *testing.T) {
	inShell(t, nil)
	b, c := strings.Repeat("b", 64), strings.Repeat("c", 64)
	known := []remote.Known{{ID: b, Name: "stu\u202edio"}}
	l := &anotherStudio{}
	l.result = func(op string) string {
		if op == "answer" {
			return `{"outcome":"done"}`
		}
		known = []remote.Known{{ID: c, Name: "stu\u202edio"}, {ID: b, Name: "old"}}
		return cardsThere(strings.Repeat("G", 26))
	}
	d := besideAnother(t, l, func() []remote.Known { return known })
	out, _, err := d.run(t, true, "yes\n", "remote", "answer", "stu\u202edio", "GGGG")
	if err != nil || !slices.Equal(l.asked, []string{"b prompts", "b answer"}) {
		t.Errorf("asked %v: %v", l.asked, err)
	}
	if at := strings.Index(out, "bbbbbbbb"); at < strings.Index(out, "| make") || !strings.Contains(out, "stu\\u{202e}dio") || strings.Contains(out, "\u202e") {
		t.Errorf("the computer is not named below the prompt: %q", out)
	}
}

func TestWhatIsSaidOfAnAnswerWhoseEffectIsNotKnown(t *testing.T) {
	inShell(t, nil)
	d, p := besideStudio(t)
	p.Ask(promptstest.Bash("p", "make"))
	p.As(prompts.Given)
	out, _, err := d.run(t, true, "", "remote")
	if err != nil {
		t.Fatal(err)
	}
	out, _, err = d.run(t, true, "yes\n", "remote", answerCommand(t, out)...)
	if err != nil || strings.Contains(out, "Allowed") || !strings.Contains(out, "cannot tell whether it counted") {
		t.Errorf("%q %v", out, err)
	}
}

func TestAPromptThereIsAnsweredOnlyByAPersonAtATerminal(t *testing.T) {
	d, p := besideStudio(t)
	p.Ask(promptstest.Bash("p1", "make"))
	inShell(t, map[string]string{"CLAUDECODE": "1"})
	for _, args := range [][]string{{"answer", "studio", "A"}, {"answer", "studio", "A", "--person"}} {
		if out, _, err := d.run(t, true, "yes\n", "remote", args...); err == nil || !strings.Contains(err.Error(), "belongs to an agent") || out != "" {
			t.Errorf("%v in an agent's shell: %q %v", args, out, err)
		}
	}
	inShell(t, nil)
	if out, _, err := d.run(t, false, "", "remote", "--person"); err != nil || strings.Contains(out, "make") || !strings.Contains(out, "only to a person at a terminal") {
		t.Errorf("a script sees the prompts: %q %v", out, err)
	}
	for _, args := range [][]string{{"answer", "studio", "A"}, {"answer", "studio", "A", "--person"}} {
		if _, _, err := d.run(t, false, "yes\n", "remote", args...); !errors.Is(err, errNoTerminal) {
			t.Errorf("%v without a terminal: %v", args, err)
		}
	}
	for _, args := range [][]string{{"answer"}, {"answer", "studio"}, {"answer", "studio", "A", "yes"}, {"answer", "studio", "A", "--json"}} {
		if _, _, err := d.run(t, true, "yes\n", "remote", args...); !errors.Is(err, errUsage) {
			t.Errorf("%v: %v", args, err)
		}
	}
	if got := p.Answers(); len(got) != 0 {
		t.Fatalf("answered: %v", got)
	}
}

func TestAPromptThereIsShownWholeBeforeItIsAnswered(t *testing.T) {
	inShell(t, nil)
	d, p := besideStudio(t)
	long := "echo \u202e start\n" + strings.Repeat("x", 9000) + "\nrm last"
	id := func() string {
		t.Helper()
		var card string
		if out, _, err := d.run(t, true, "", "remote"); err != nil {
			t.Fatal(err)
		} else {
			card = answerCommand(t, out)[2]
		}
		return card
	}
	for answer, want := range map[string]struct{ told, said string }{
		"yes\n": {"p once", "Allowed once."}, "no\n": {"p deny", "Denied."}, "\n": {"", "stays open"}, "y\n": {"", "stays open"}, "": {"", "stays open"},
	} {
		p.Ask()
		p.Ask(promptstest.Bash("p", long))
		before := len(p.Answers())
		out, shown, err := d.run(t, true, answer, "remote", "answer", "studio", strings.ToLower(id()))
		for _, part := range []string{"claude", "Bash", "work", "/w/proj", "  | echo \\u{202e} start\n", strings.Repeat("x", 9000), "  | rm last\n"} {
			if !strings.Contains(out, part) {
				t.Errorf("%q: not shown: %.40q", answer, part)
			}
		}
		all := out + shown
		if err != nil {
			all += err.Error()
		}
		told := strings.Join(p.Answers()[before:], ",")
		if told != want.told || !strings.Contains(all, want.said) {
			t.Errorf("%q: told %q, said %.200q", answer, told, all[max(0, len(all)-200):])
		}
	}

	part := promptstest.Bash("p2", "half")
	part.Whole = false
	p.Ask(part)
	if out, shown, err := d.run(t, true, "yes\n", "remote", "answer", "studio", id()); err != nil || !strings.Contains(out, "only be denied") || !strings.Contains(shown, "Deny it?") {
		t.Errorf("not whole: %q %q %v", out, shown, err)
	}
	if got := p.Answers(); got[len(got)-1] != "p2 deny" {
		t.Errorf("a yes to what is not whole: %v", got)
	}

	p.Ask(promptstest.Bash("p3", "late"))
	p.As(prompts.Already)
	if _, _, err := d.run(t, true, "yes\n", "remote", "answer", "studio", id()); err == nil || !strings.Contains(err.Error(), "already answered") {
		t.Errorf("late: %v", err)
	}
	if _, _, err := d.run(t, true, "yes\n", "remote", "answer", "studio", "ZZ"); err == nil || !strings.Contains(err.Error(), "0 open prompts") {
		t.Errorf("an unknown prompt: %v", err)
	}
	if out, _, err := d.run(t, true, "", "remote"); err != nil || !strings.Contains(out, "you can read there, not write, and answer permission prompts") {
		t.Errorf("the list: %q %v", out, err)
	}
	if !slices.Contains(p.Answers(), "p3 once") {
		t.Error("the late answer was not asked for")
	}
}
