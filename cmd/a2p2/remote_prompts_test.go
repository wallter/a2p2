package main

import (
	"context"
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

func TestAPromptThereIsAnsweredOnlyByAPersonAtATerminal(t *testing.T) {
	d, p := besideStudio(t)
	p.Ask(promptstest.Bash("p1", "make"))
	inShell(t, map[string]string{"CLAUDECODE": "1"})
	for _, args := range [][]string{{"prompts", "studio"}, {"answer", "studio", "A"}, {"answer", "studio", "A", "--person"}} {
		if out, _, err := d.run(t, true, "yes\n", "remote", args...); err == nil || !strings.Contains(err.Error(), "belongs to an agent") || out != "" {
			t.Errorf("%v in an agent's shell: %q %v", args, out, err)
		}
	}
	inShell(t, nil)
	for _, args := range [][]string{{"prompts", "studio"}, {"prompts", "studio", "--person"}, {"answer", "studio", "A", "--person"}} {
		if _, _, err := d.run(t, false, "yes\n", "remote", args...); !errors.Is(err, errNoTerminal) {
			t.Errorf("%v without a terminal: %v", args, err)
		}
	}
	for _, args := range [][]string{{"prompts"}, {"answer", "studio"}, {"answer", "studio", "A", "yes"}, {"prompts", "studio", "A"}, {"answer", "studio", "A", "--json"}} {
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
		if out, _, err := d.run(t, true, "", "remote", "prompts", "studio"); err != nil {
			t.Fatal(err)
		} else {
			card, _, _ = strings.Cut(out, " ")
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
