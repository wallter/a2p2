package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/prompts"
)

// screen is Claude Code as `claude agents --json` shows it.
type screen struct {
	state atomic.Value // node.SessionState
	fails atomic.Bool
	looks atomic.Int32
}

func (s *screen) list(context.Context, string) ([]node.LiveSession, error) {
	s.looks.Add(1)
	if s.fails.Load() {
		return nil, errUnreadable
	}
	return []node.LiveSession{{ID: "s1", Name: "work", State: s.state.Load().(node.SessionState)}}, nil
}

// hook is one waiting hook.
type hook struct {
	kill context.CancelFunc
	end  chan prompts.Verdict
}

func (h hook) verdict(t *testing.T) prompts.Verdict {
	t.Helper()
	synctest.Wait()
	select {
	case v := <-h.end:
		return v
	default:
		t.Fatal("the hook still waits")
		return ""
	}
}

func bash(command string) ClaudeAsk {
	in, _ := json.Marshal(map[string]string{"command": command})
	return ClaudeAsk{Session: "s1", Folder: "/w", Tool: "Bash", Input: in}
}

type stage struct {
	t      *testing.T
	screen *screen
	src    *ClaudePrompts
	board  *prompts.Board
	could  *atomic.Bool // somebody could answer
}

func (s stage) ask(a ClaudeAsk) hook {
	ctx, kill := context.WithCancel(s.t.Context())
	h := hook{kill, make(chan prompts.Verdict, 1)}
	go func() { h.end <- s.src.Ask(ctx, a) }()
	synctest.Wait()
	return h
}

func (s stage) card() prompts.Card {
	s.t.Helper()
	cs, _ := s.board.Open()
	if len(cs) != 1 {
		s.t.Fatalf("%d cards, want one", len(cs))
	}
	return cs[0]
}

func (s stage) answer(c prompts.Card, v prompts.Verdict) prompts.Outcome {
	s.t.Helper()
	_, as, err := s.board.Answer(s.t.Context(), c.ID, c.Hash, v)
	if err != nil {
		s.t.Fatal(err)
	}
	return as
}

func onStage(t *testing.T, fn func(s stage)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		sc := &screen{}
		sc.state.Store(node.SessionPermission)
		src := &ClaudePrompts{list: sc.list, poke: make(chan struct{}, 1)}
		var could atomic.Bool
		could.Store(true)
		b := prompts.NewBoard(could.Load, src)
		ctx, stop := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); b.Run(ctx) }()
		synctest.Wait()
		fn(stage{t, sc, src, b, &could})
		stop()
		<-done
	})
}

func TestAPromptOfClaudeCodeIsAnsweredFromElsewhere(t *testing.T) {
	for _, v := range []prompts.Verdict{prompts.Once, prompts.Deny} {
		onStage(t, func(s stage) {
			h := s.ask(bash("make"))
			c := s.card()
			if c.Harness != "claude" || c.Name != "work" || c.Folder != "/w" || c.Tool != "Bash" || c.Text != "make" || !c.Whole {
				t.Fatalf("card %+v", c)
			}
			if as := s.answer(c, v); as != prompts.Given || h.verdict(t) != v { // no transcript, so nothing more is claimed
				t.Fatalf("%s: %q", v, as)
			}
		})
	}
}

func TestAnsweredAtTheComputerFirst(t *testing.T) {
	onStage(t, func(s stage) {
		h := s.ask(bash("make"))
		c := s.card()
		s.screen.state.Store(node.SessionWorking) // since the last look
		if as := s.answer(c, prompts.Once); as != prompts.Already || h.verdict(t) != "" {
			t.Fatalf("%q", as)
		}

		s.screen.state.Store(node.SessionPermission)
		h = s.ask(bash("make"))
		c = s.card()
		s.screen.state.Store(node.SessionIdle)
		time.Sleep(often + time.Second)
		if h.verdict(t) != "" {
			t.Fatal("the hook got an answer that nobody gave")
		}
		if as := s.answer(c, prompts.Once); as != prompts.Already {
			t.Fatalf("after the card went away: %q", as)
		}
	})
}

func TestAHookThatIsCutAnswersNothing(t *testing.T) {
	for state, want := range map[node.SessionState]prompts.Outcome{node.SessionPermission: prompts.Gone, node.SessionIdle: prompts.Already} {
		onStage(t, func(s stage) {
			h := s.ask(bash("make"))
			c := s.card()
			s.screen.state.Store(state)
			h.kill()
			if h.verdict(t) != "" {
				t.Fatal("a verdict")
			}
			if as := s.answer(c, prompts.Once); as != want {
				t.Errorf("%s: %q, want %q", state, as, want)
			}
		})
	}
}

func TestTheHookEndsAtOnceWhenItMustNotWait(t *testing.T) {
	sub, question, plan := bash("make"), bash("make"), bash("make")
	sub.SubAgent, question.Tool, plan.Tool = true, "AskUserQuestion", "ExitPlanMode"
	onStage(t, func(s stage) {
		for what, a := range map[string]ClaudeAsk{"a sub-agent": sub, "a question": question, "a plan": plan} {
			if v := s.ask(a).verdict(t); v != "" {
				t.Errorf("%s: %q", what, v)
			}
		}
		s.could.Store(false)
		s.board.Look()
		synctest.Wait()
		if v := s.ask(bash("make")).verdict(t); v != "" || s.screen.looks.Load() != 0 {
			t.Errorf("nobody could answer: %q after %d looks", v, s.screen.looks.Load())
		}
	})
}

func TestTheHookEndsWhenNobodyCanAnswerAnyMore(t *testing.T) {
	onStage(t, func(s stage) {
		h := s.ask(bash("make"))
		s.card()
		s.could.Store(false)
		s.board.Look()
		if v := h.verdict(t); v != "" {
			t.Errorf("%q", v)
		}
	})
}

// No dialog on the screen: the hook would hide it, so it ends.
func TestAPromptThatTheSessionDoesNotShowGetsNoCard(t *testing.T) {
	onStage(t, func(s stage) {
		s.screen.state.Store(node.SessionWorking)
		h := s.ask(bash("make"))
		if cs, _ := s.board.Open(); len(cs) != 0 {
			t.Fatal("a card")
		}
		time.Sleep(notWaiting + soon)
		if v := h.verdict(t); v != "" {
			t.Errorf("%q", v)
		}
		s.screen.fails.Store(true)
		if v := s.ask(bash("make")).verdict(t); v != "" {
			t.Errorf("a version that cannot be read: %q", v)
		}
	})
}

func TestOneFailedLookTakesNoCardAway(t *testing.T) {
	onStage(t, func(s stage) {
		h := s.ask(bash("make"))
		c := s.card()
		s.screen.fails.Store(true)
		time.Sleep(often + time.Second)
		s.screen.fails.Store(false)
		time.Sleep(often)
		if s.card().ID != c.ID {
			t.Fatal("another card")
		}
		s.screen.fails.Store(true)
		time.Sleep(time.Minute)
		if h.verdict(t) != "" || s.answer(c, prompts.Once) != prompts.Gone {
			t.Fatal("a prompt that cannot be looked after stays")
		}
	})
}

func TestLooksAreFewAndEndWithTheLastPrompt(t *testing.T) {
	onStage(t, func(s stage) {
		h := s.ask(bash("make"))
		time.Sleep(time.Hour)
		if n := s.screen.looks.Load(); n > 500 {
			t.Errorf("%d looks in an hour", n)
		}
		s.answer(s.card(), prompts.Deny)
		h.verdict(t)
		n := s.screen.looks.Load()
		time.Sleep(time.Hour)
		if now := s.screen.looks.Load(); now != n {
			t.Errorf("%d looks without a prompt", now-n)
		}
	})
}

func TestTwoPromptsOfASessionAreTwoCards(t *testing.T) {
	onStage(t, func(s stage) {
		one, two := s.ask(bash("one")), s.ask(bash("two"))
		cs, _ := s.board.Open()
		if len(cs) != 2 {
			t.Fatalf("%d cards", len(cs))
		}
		i := slices.IndexFunc(cs, func(c prompts.Card) bool { return c.Text == "two" })
		if s.answer(cs[i], prompts.Once) != prompts.Given || two.verdict(t) != prompts.Once {
			t.Fatal("not answered")
		}
		if s.card().Text != "one" {
			t.Fatal("the other one is gone")
		}
		one.kill()
		one.verdict(t)
	})
}

func TestAnAnswerWithoutAHookIsAnError(t *testing.T) {
	src := &ClaudePrompts{list: (&screen{}).listNone, open: []*claudePrompt{{Prompt: prompts.Prompt{ID: "1"}, answer: make(chan prompts.Verdict), over: make(chan struct{})}}}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if as, err := src.Answer(ctx, "1", prompts.Once); as == prompts.Done || !errors.Is(err, errNoHook) {
		t.Fatalf("%q %v", as, err)
	}
}

func (s *screen) listNone(context.Context, string) ([]node.LiveSession, error) {
	return nil, errUnreadable
}
