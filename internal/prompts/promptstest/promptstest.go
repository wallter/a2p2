// Package promptstest gives tests a Board with a program whose prompts they set.
package promptstest

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/prompts"
)

// Program is a prompts.Source that keeps what it was told.
type Program struct {
	mu      sync.Mutex
	set     func([]prompts.Prompt)
	answers []string
	as      prompts.Outcome
	running chan struct{}
}

func (p *Program) Harness() string { return "claude" }

func (p *Program) Run(ctx context.Context, set func([]prompts.Prompt)) error {
	p.mu.Lock()
	p.set = set
	p.mu.Unlock()
	close(p.running)
	<-ctx.Done()
	return ctx.Err()
}

func (p *Program) Answer(_ context.Context, id string, v prompts.Verdict) (prompts.Outcome, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.answers = append(p.answers, id+" "+string(v))
	return p.as, nil
}

// Answers are the ids and verdicts that reached the program.
func (p *Program) Answers() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string{}, p.answers...)
}

// Ask replaces the open prompts.
func (p *Program) Ask(ps ...prompts.Prompt) {
	p.mu.Lock()
	set := p.set
	p.mu.Unlock()
	set(ps)
}

// As sets what the program makes of an answer.
func (p *Program) As(o prompts.Outcome) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.as = o
}

// Bash is a prompt for a command.
func Bash(id, command string) prompts.Prompt {
	return prompts.Prompt{ID: id, Session: "0123-session", Name: "work", Folder: "/w/proj", Tool: "Bash", Text: command, Whole: true, Since: time.Now()}
}

// Board runs a Board until the test ends.
func Board(t *testing.T) (*prompts.Board, *Program) {
	t.Helper()
	p := &Program{as: prompts.Done, running: make(chan struct{})}
	b := prompts.NewBoard(func() bool { return true }, p)
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); b.Run(ctx) }()
	t.Cleanup(func() { stop(); <-done })
	<-p.running
	return b, p
}
