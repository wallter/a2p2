package prompts

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// program is a Source whose prompts a test sets.
type program struct {
	set     func([]Prompt)
	runs    atomic.Int32
	running atomic.Bool
	quit    chan struct{}
	answers []string
	as      Outcome
	err     error
	hold    chan struct{} // an answer waits for it, if it is there
}

func newProgram() *program { return &program{quit: make(chan struct{}, 1), as: Done} }

func (p *program) Harness() string { return "fake" }
func (p *program) Run(ctx context.Context, set func([]Prompt)) error {
	p.set = set
	p.runs.Add(1)
	p.running.Store(true)
	defer p.running.Store(false)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.quit:
		return errors.New("not there")
	}
}
func (p *program) Answer(_ context.Context, id string, v Verdict) (Outcome, error) {
	p.answers = append(p.answers, id+" "+string(v))
	if p.hold != nil {
		<-p.hold
	}
	return p.as, p.err
}

func ask(id, text string) Prompt {
	return Prompt{ID: id, Session: "s1", Name: "work", Folder: "/w", Tool: "Bash", Text: text, Whole: true}
}

// board runs a Board with one program inside a bubble.
func board(t *testing.T, fn func(b *Board, p *program, granted *atomic.Bool)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		var granted atomic.Bool
		granted.Store(true)
		p := newProgram()
		b := NewBoard(granted.Load, p)
		ctx, stop := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); b.Run(ctx) }()
		synctest.Wait()
		fn(b, p, &granted)
		stop()
		<-done
		if cs, _ := b.Open(); len(cs) != 0 {
			t.Errorf("%d prompts are open after the end", len(cs))
		}
	})
}

func one(t *testing.T, b *Board) Card {
	t.Helper()
	cs, _ := b.Open()
	if len(cs) != 1 {
		t.Fatalf("%d prompts, want one", len(cs))
	}
	return cs[0]
}

func TestAPromptIsAnsweredOnceByItsRandomIDAndHash(t *testing.T) {
	board(t, func(b *Board, p *program, _ *atomic.Bool) {
		p.set([]Prompt{ask("7", "make")})
		c := one(t, b)
		if c.ID == "7" || !ValidID(c.ID) || c.Harness != "fake" {
			t.Fatalf("card %+v", c)
		}
		if _, as, err := b.Answer(t.Context(), "7", c.Hash, Once); as != Gone || err != nil {
			t.Errorf("by the ID of the program: %q %v", as, err)
		}
		if got, as, err := b.Answer(t.Context(), c.ID, c.Hash, Once); as != Done || err != nil || got.Session != "s1" {
			t.Fatalf("%+v %q %v", got, as, err)
		}
		if _, as, _ := b.Answer(t.Context(), c.ID, c.Hash, Deny); as != Already {
			t.Errorf("a second answer: %q", as)
		}
		if !slices.Equal(p.answers, []string{"7 once"}) {
			t.Errorf("the program got %v", p.answers)
		}
	})
}

func TestAPromptIsNotOfferedAgainWhileItsAnswerIsOnItsWay(t *testing.T) {
	board(t, func(b *Board, p *program, _ *atomic.Bool) {
		p.hold = make(chan struct{})
		none := func(when string) {
			t.Helper()
			if cs, _ := b.Open(); len(cs) != 0 {
				t.Errorf("%s: %d cards", when, len(cs))
			}
		}
		still := []Prompt{ask("7", "make")}
		p.set(still)
		c := one(t, b)
		done := make(chan Outcome)
		go func() { _, as, _ := b.Answer(t.Context(), c.ID, c.Hash, Once); done <- as }()
		synctest.Wait()
		p.set(still)
		none("listed again")
		p.set(nil)
		p.set(still)
		none("left out and listed again")
		close(p.hold)
		if as := <-done; as != Done {
			t.Errorf("%q", as)
		}
		p.set(still) // a list from before the answer
		none("listed after the answer")
		p.set(nil)
		p.set([]Prompt{ask("8", "make")})
		one(t, b)
		if !slices.Equal(p.answers, []string{"7 once"}) {
			t.Errorf("the program got %v", p.answers)
		}
	})
}

func TestAnIDHasTheFormOfTheBoard(t *testing.T) {
	for _, id := range []string{"", "ABC", "\x1b[2J" + strings.Repeat("A", 22), strings.Repeat("a", 26), strings.Repeat("A", 200), strings.Repeat("A", 25) + "\n"} {
		if ValidID(id) {
			t.Errorf("%.30q", id)
		}
	}
}

func TestAnAnswerToAnotherTextIsRefused(t *testing.T) {
	board(t, func(b *Board, p *program, _ *atomic.Bool) {
		p.set([]Prompt{ask("7", "make")})
		was := one(t, b)
		p.set([]Prompt{ask("7", "make; rm -r .")})
		if now := one(t, b); now.ID != was.ID || now.Hash == was.Hash {
			t.Fatalf("%+v, then %+v", was, now)
		}
		for _, shown := range []string{was.Hash, ""} {
			if _, _, err := b.Answer(t.Context(), was.ID, shown, Once); !errors.Is(err, ErrChanged) {
				t.Errorf("shown %.6q: %v", shown, err)
			}
		}
		if len(p.answers) != 0 {
			t.Errorf("the program got %v", p.answers)
		}
	})
}

func TestWhatIsNotShownWholeCanOnlyBeDenied(t *testing.T) {
	without := func(change func(*Prompt)) Prompt { p := ask("1", "make"); change(&p); return p }
	for what, q := range map[string]Prompt{
		"said by the program": without(func(p *Prompt) { p.Whole = false }),
		"too long":            ask("1", strings.Repeat("é", MaxText)),
		"not text":            ask("1", "a\xffb"),
		"no text":             ask("1", ""),
		"no folder":           without(func(p *Prompt) { p.Folder = "" }),
		"a relative folder":   without(func(p *Prompt) { p.Folder = "build" }),
		"a folder of a home":  without(func(p *Prompt) { p.Folder = "~/x" }),
		"no session":          without(func(p *Prompt) { p.Session = "" }),
		"no tool":             without(func(p *Prompt) { p.Tool = "" }),
	} {
		board(t, func(b *Board, p *program, _ *atomic.Bool) {
			p.set([]Prompt{q})
			c := one(t, b)
			if len(c.Text) > MaxText || c.Whole {
				t.Errorf("%s: %d bytes, whole %v", what, len(c.Text), c.Whole)
			}
			if _, _, err := b.Answer(t.Context(), c.ID, c.Hash, Once); !errors.Is(err, ErrNotWhole) {
				t.Errorf("%s: allowed: %v", what, err)
			}
			if _, as, err := b.Answer(t.Context(), c.ID, c.Hash, Deny); as != Done || err != nil {
				t.Errorf("%s: denied: %q %v", what, as, err)
			}
		})
	}
}

func TestOnlyOnceAndDenyAreAnswers(t *testing.T) {
	board(t, func(b *Board, p *program, _ *atomic.Bool) {
		p.set([]Prompt{ask("1", "make")})
		c := one(t, b)
		for _, v := range []Verdict{"", "always", "allow", "ONCE"} {
			if _, _, err := b.Answer(t.Context(), c.ID, c.Hash, v); !errors.Is(err, ErrVerdict) {
				t.Errorf("%q: %v", v, err)
			}
		}
		one(t, b)
	})
}

func TestALateAnswerSaysWhatBecameOfThePrompt(t *testing.T) {
	board(t, func(b *Board, p *program, _ *atomic.Bool) {
		late := func(what string, want Outcome, end func()) {
			p.set([]Prompt{ask(what, "make")})
			c := one(t, b)
			end()
			synctest.Wait()
			if _, as, err := b.Answer(t.Context(), c.ID, c.Hash, Once); as != want || err != nil {
				t.Errorf("%s: %q %v", what, as, err)
			}
		}
		late("answered there", Already, func() { p.set(nil) })
		late("no way to answer", Gone, func() { p.set([]Prompt{{ID: "no way to answer", Lost: true}}) })
		late("the program ended", Gone, func() { p.quit <- struct{}{} })
		if len(p.answers) != 0 {
			t.Errorf("the program got %v", p.answers)
		}
	})
}

func TestAnAnswerThatFailsIsNotRepeatedAndSaysNothingOfThePrompt(t *testing.T) {
	board(t, func(b *Board, p *program, _ *atomic.Bool) {
		p.err = errors.New("could not write: make secret")
		p.set([]Prompt{ask("1", "make secret")})
		c := one(t, b)
		if _, _, err := b.Answer(t.Context(), c.ID, c.Hash, Once); !errors.Is(err, ErrFailed) || strings.Contains(err.Error(), "secret") {
			t.Fatal(err)
		}
		if _, as, err := b.Answer(t.Context(), c.ID, c.Hash, Once); as != Gone || err != nil || len(p.answers) != 1 {
			t.Errorf("again: %q %v, the program got %v", as, err, p.answers)
		}
	})
}

func TestNothingIsWatchedWhileNobodyCouldAnswer(t *testing.T) {
	board(t, func(b *Board, p *program, granted *atomic.Bool) {
		p.set([]Prompt{ask("1", "make")})
		set := p.set
		granted.Store(false)
		b.Look()
		synctest.Wait()
		if p.running.Load() {
			t.Fatal("still watched after the permission ended")
		}
		set([]Prompt{ask("2", "make")}) // of a watch that is over
		if cs, version := b.Open(); len(cs) != 0 || version != "" {
			t.Fatalf("open: %v %q", cs, version)
		}
		b.PageUsed()
		synctest.Wait()
		if !p.running.Load() {
			t.Fatal("not watched although the page is used")
		}
		time.Sleep(PageUse - time.Second)
		b.PageUsed()
		time.Sleep(PageUse - time.Second)
		if !p.running.Load() || p.runs.Load() != 2 {
			t.Fatal("the watch ended while the page was used")
		}
		time.Sleep(lookAgain + time.Second)
		synctest.Wait()
		if p.running.Load() {
			t.Fatal("still watched long after the page was used")
		}
	})
}

func TestAProgramThatIsNotThereIsTriedAgain(t *testing.T) {
	board(t, func(b *Board, p *program, _ *atomic.Bool) {
		p.quit <- struct{}{}
		synctest.Wait()
		if err := b.Trouble()["fake"]; err == nil {
			t.Error("nothing says why it is not watched")
		}
		time.Sleep(sourceAgain + time.Second)
		synctest.Wait()
		if p.runs.Load() != 2 {
			t.Fatalf("started %d times", p.runs.Load())
		}
		if err := b.Trouble()["fake"]; err != nil {
			t.Errorf("watched again, and it says %v", err)
		}
	})
}

func TestTheVersionChangesWithThePrompts(t *testing.T) {
	board(t, func(b *Board, p *program, _ *atomic.Bool) {
		version := func(ps ...Prompt) string {
			p.set(ps)
			_, v := b.Open()
			return v
		}
		a := version(ask("1", "make"))
		if same := version(ask("1", "make")); a == "" || same != a {
			t.Errorf("%q, then %q without a change", a, same)
		}
		if other := version(ask("1", "make"), ask("2", "make")); other == a {
			t.Error("a second prompt changes nothing")
		}
		if none := version(); none != "" {
			t.Errorf("without prompts: %q", none)
		}
	})
}
