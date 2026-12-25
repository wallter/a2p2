package sessions

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/prompts"
)

// transcript is what Claude Code writes of equal calls of one turn (2.1.358).
type transcript struct {
	path string
	text strings.Builder
}

func newTranscript(t *testing.T) *transcript {
	return &transcript{path: filepath.Join(t.TempDir(), "s.jsonl")}
}

func (tr *transcript) line(format string, args ...any) {
	fmt.Fprintf(&tr.text, format+"\n", args...)
	if err := os.WriteFile(tr.path, []byte(tr.text.String()), 0o600); err != nil {
		panic(err)
	}
}

func (tr *transcript) call(id string) {
	tr.line(`{"timestamp":%q,"message":{"content":[{"type":"tool_use","id":%q,"name":"Read","input":{"file_path":"/x"}}]}}`, time.Now().Format(time.RFC3339Nano), id)
}

// result is that of the call id; by is who decided: hook or user_temporary.
func (tr *transcript) result(id, by string) {
	tr.line(`{"timestamp":%q,"permissionDecision":{"source":%q},"message":{"content":[{"type":"tool_result","tool_use_id":%q}]}}`, time.Now().Format(time.RFC3339Nano), by, id)
}

func (tr *transcript) ask() ClaudeAsk {
	return ClaudeAsk{Session: "s1", Folder: "/w", Tool: "Read", Input: json.RawMessage(`{"file_path":"/x"}`), Transcript: tr.path}
}

// Claude Code runs equal reads at the same time, each with a hook of its own, and
// the hook is not told which call it is for.
func TestTheResultOfOneOfTwoEqualCallsTakesNoCardAway(t *testing.T) {
	tr := newTranscript(t)
	onStage(t, func(s stage) {
		tr.call("1")
		tr.call("2")
		one, two := s.ask(tr.ask()), s.ask(tr.ask())
		time.Sleep(soon)
		tr.result("1", "user_temporary") // the dialog of the other one stands now
		time.Sleep(3 * often)
		if cs, _ := s.board.Open(); len(cs) != 2 {
			t.Fatalf("%d cards, want both", len(cs))
		}
		tr.result("2", "user_temporary")
		s.screen.state.Store(node.SessionIdle)
		time.Sleep(3 * often)
		if one.verdict(t) != "" || two.verdict(t) != "" {
			t.Fatal("a verdict that nobody gave")
		}
		if cs, _ := s.board.Open(); len(cs) != 0 {
			t.Fatalf("%d cards after the end", len(cs))
		}
	})
}

func TestAnAnswerToOneOfTwoEqualCallsClaimsNothing(t *testing.T) {
	for name, c := range map[string]struct {
		then func(tr *transcript)
		want prompts.Outcome
	}{
		"nothing is written":           {func(*transcript) {}, prompts.Given},
		"one has a result of the hook": {func(tr *transcript) { tr.result("1", "hook") }, prompts.Given},
		"one was answered there":       {func(tr *transcript) { tr.result("2", "user_temporary") }, prompts.Given},
		"both of different ones":       {func(tr *transcript) { tr.result("1", "hook"); tr.result("2", "user_temporary") }, prompts.Given},
		"both of the hook":             {func(tr *transcript) { tr.result("1", "hook"); tr.result("2", "hook") }, prompts.Done},
		"both were answered there":     {func(tr *transcript) { tr.result("1", "user_temporary"); tr.result("2", "user_temporary") }, prompts.Already},
	} {
		tr := newTranscript(t)
		onStage(t, func(s stage) {
			tr.call("1")
			tr.call("2")
			h := s.ask(tr.ask())
			card := s.card()
			time.AfterFunc(settleEvery, func() { c.then(tr) })
			if as := s.answer(card, prompts.Once); as != c.want || h.verdict(t) != prompts.Once {
				t.Errorf("%s: %q, want %q", name, as, c.want)
			}
		})
	}
}

// Equal commands of one turn are asked one after the other.
func TestAnEqualCallThatEndedBeforeIsNotMeant(t *testing.T) {
	tr := newTranscript(t)
	onStage(t, func(s stage) {
		tr.call("1")
		tr.call("2")
		tr.result("1", "user_temporary")
		time.Sleep(time.Millisecond)
		h := s.ask(tr.ask())
		card := s.card()
		time.AfterFunc(settleEvery, func() { tr.result("2", "hook") })
		if as := s.answer(card, prompts.Deny); as != prompts.Done || h.verdict(t) != prompts.Deny {
			t.Errorf("%q", as)
		}
	})
}

func TestMoreHooksThanCardsDoNotWait(t *testing.T) {
	onStage(t, func(s stage) {
		var hooks []hook
		for i := range prompts.MaxOpen {
			hooks = append(hooks, s.ask(bash(fmt.Sprint("make ", i))))
		}
		cs, _ := s.board.Open()
		if len(cs) != prompts.MaxOpen {
			t.Fatalf("%d cards", len(cs))
		}
		if v := s.ask(bash("one more")).verdict(t); v != "" {
			t.Fatalf("%q", v)
		}
		hooks[0].kill()
		hooks[0].verdict(t)
		h := s.ask(bash("now there is room"))
		if cs, _ := s.board.Open(); len(cs) != prompts.MaxOpen {
			t.Fatalf("%d cards after one ended", len(cs))
		}
		h.kill()
	})
}
