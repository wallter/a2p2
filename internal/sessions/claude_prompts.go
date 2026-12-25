package sessions

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/prompts"
)

const (
	// notWaiting is how long a session may take to say that it waits for the
	// person. One that does not has no dialog on its screen: the hook ends, so that
	// it gets one.
	notWaiting = 3 * time.Second
	soon       = 300 * time.Millisecond // between two looks until then
	// Each look is a process of some 30 ms. After lookOften an open prompt is
	// looked at only every seldom.
	often     = 2 * time.Second
	lookOften = 5 * time.Minute
	seldom    = 10 * time.Second
	// maxBlind is how many looks in a row may fail before a prompt is given up.
	maxBlind = 3
	// settleFor is how long Claude Code gets to write down whose answer it took. A
	// denied call has its result at once, an allowed one when it has ended.
	settleFor   = time.Second
	settleEvery = 50 * time.Millisecond
)

// ClaudeAsk is what the PermissionRequest hook of Claude Code tells the daemon.
type ClaudeAsk struct {
	Session    string          `json:"session"`
	Folder     string          `json:"folder"`
	Tool       string          `json:"tool"`
	Input      json.RawMessage `json:"input"`
	SubAgent   bool            `json:"sub_agent,omitempty"`
	Transcript string          `json:"transcript,omitempty"`
	Config     string          `json:"config,omitempty"` // its CLAUDE_CONFIG_DIR
}

// ClaudePrompts are the permission prompts of Claude Code (tried with 2.1.358).
// Its hook calls Ask and waits while the dialog stands on the screen of the
// session; the first answer counts. The hook is not told of an answer there, so
// an open prompt is looked after until the session no longer waits for it.
type ClaudePrompts struct {
	list func(ctx context.Context, config string) ([]node.LiveSession, error)
	poke chan struct{}

	mu   sync.Mutex
	set  func([]prompts.Prompt) // nil while nobody could answer
	open []*claudePrompt
}

type claudePrompt struct {
	prompts.Prompt
	ask    ClaudeAsk
	seen   bool // the session was seen waiting: the dialog is there
	blind  int
	answer chan prompts.Verdict
	over   chan struct{} // closed when the hook is to end without an answer
}

// NewClaudePrompts makes the Source of a daemon with the home a2p2Home.
func NewClaudePrompts(a2p2Home string) *ClaudePrompts {
	return &ClaudePrompts{list: claude{userPlaces(a2p2Home)}.in, poke: make(chan struct{}, 1)}
}

func (c *ClaudePrompts) Harness() string { return "claude" }

// Run looks after the open prompts. Without any it does nothing.
func (c *ClaudePrompts) Run(ctx context.Context, set func([]prompts.Prompt)) error {
	c.mu.Lock()
	c.set = set
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.set = nil
		for _, p := range slices.Clone(c.open) {
			c.end(p, false)
		}
	}()
	for {
		var next <-chan time.Time
		if d := c.pause(); d > 0 {
			next = time.After(d)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.poke:
		case <-next:
		}
		c.mu.Lock()
		open := slices.Clone(c.open)
		c.mu.Unlock()
		c.look(ctx, open)
	}
}

func (c *ClaudePrompts) pause() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	d := time.Duration(0)
	for _, p := range c.open {
		next := seldom
		if !p.seen {
			next = soon
		} else if time.Since(p.Since) < lookOften {
			next = often
		}
		if d == 0 || next < d {
			d = next
		}
	}
	return d
}

// Ask waits for a person's answer to one prompt; empty: none, and Claude Code goes
// on as if it had not asked. ctx ends with the hook.
func (c *ClaudePrompts) Ask(ctx context.Context, a ClaudeAsk) prompts.Verdict {
	// A question is no permission. For a sub-agent Claude Code shows its dialog
	// only once the hook has ended, so waiting would hide it.
	if a.SubAgent || a.Session == "" || slices.Contains([]string{"AskUserQuestion", "ExitPlanMode"}, a.Tool) {
		return ""
	}
	text, whole := claudeText(a.Tool, a.Input)
	p := &claudePrompt{ask: a, answer: make(chan prompts.Verdict), over: make(chan struct{}),
		Prompt: prompts.Prompt{ID: rand.Text(), Session: a.Session, Folder: a.Folder, Tool: a.Tool, Text: text, Whole: whole, Since: time.Now()}}
	c.mu.Lock()
	if c.set == nil || len(c.open) >= prompts.MaxOpen {
		c.mu.Unlock()
		return ""
	}
	c.open = append(c.open, p)
	c.mu.Unlock()
	select {
	case c.poke <- struct{}{}:
	default:
	}
	select {
	case v := <-p.answer:
		return v
	case <-p.over:
		return ""
	case <-ctx.Done():
	}
	// Esc at the computer ends the hook too; else it was cut, and the dialog stays.
	look, cancel := context.WithTimeout(context.WithoutCancel(ctx), askFor)
	defer cancel()
	waits, err := c.waits(look, p)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.end(p, waits || err != nil)
	return ""
}

// end takes a prompt away and lets its hook end. lost: it is still asked there.
// c.mu is held.
func (c *ClaudePrompts) end(p *claudePrompt, lost bool) {
	i := slices.Index(c.open, p)
	if i < 0 {
		return
	}
	p.Lost = lost
	if lost {
		c.tell()
	}
	c.open = slices.Delete(c.open, i, i+1)
	c.tell()
	close(p.over)
}

// tell gives the Board what can be answered now. c.mu is held.
func (c *ClaudePrompts) tell() {
	if c.set == nil {
		return
	}
	var ps []prompts.Prompt
	for _, p := range c.open {
		if p.seen {
			ps = append(ps, p.Prompt)
		}
	}
	c.set(ps)
}

// look asks once for each configuration folder what the sessions do.
func (c *ClaudePrompts) look(ctx context.Context, open []*claudePrompt) {
	type answer struct {
		all []node.LiveSession
		err error
	}
	asked := map[string]answer{}
	for _, p := range open {
		a, ok := asked[p.ask.Config]
		if !ok {
			one, cancel := context.WithTimeout(ctx, askFor)
			a.all, a.err = c.list(one, p.ask.Config)
			cancel()
			asked[p.ask.Config] = a
		}
		if ctx.Err() != nil {
			return
		}
		name, waits := waitsIn(a.all, p)
		c.mu.Lock()
		switch {
		case a.err != nil:
			if p.blind++; !p.seen || p.blind >= maxBlind {
				c.end(p, true)
			}
		case waits:
			p.blind = 0
			if !p.seen {
				p.seen, p.Name = true, name
				c.tell()
			}
		case p.seen || time.Since(p.Since) >= notWaiting:
			c.end(p, false)
		}
		c.mu.Unlock()
	}
}

// waitsIn reports whether the session still waits for the answer to p.
func waitsIn(all []node.LiveSession, p *claudePrompt) (name string, waits bool) {
	i := slices.IndexFunc(all, func(s node.LiveSession) bool { return s.ID == p.Session })
	if i < 0 || all[i].State != node.SessionPermission {
		return "", false
	}
	return clip(all[i].Name, maxText), !callsOf(p.ask, p.Since).ended()
}

func (c *ClaudePrompts) waits(ctx context.Context, p *claudePrompt) (bool, error) {
	all, err := c.list(ctx, p.ask.Config)
	if err != nil {
		return false, err
	}
	_, waits := waitsIn(all, p)
	return waits, nil
}

var errNoHook = errors.New("the hook has ended")

// Answer gives the hook the verdict, unless the prompt was answered at the
// computer since the last look.
func (c *ClaudePrompts) Answer(ctx context.Context, id string, v prompts.Verdict) (prompts.Outcome, error) {
	c.mu.Lock()
	i := slices.IndexFunc(c.open, func(p *claudePrompt) bool { return p.ID == id })
	if i < 0 {
		c.mu.Unlock()
		return prompts.Already, nil
	}
	p := c.open[i]
	c.mu.Unlock()
	if waits, err := c.waits(ctx, p); err == nil && !waits {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.end(p, false)
		return prompts.Already, nil
	}
	select {
	case p.answer <- v:
		c.mu.Lock()
		c.end(p, false)
		c.mu.Unlock()
		return counted(ctx, p, v), nil
	case <-p.over:
		return prompts.Gone, nil
	case <-ctx.Done():
		return prompts.Gone, errNoHook
	}
}

// counted tells whether the answer v was the first one: the person at the computer
// can press a key while the hook hands v over.
func counted(ctx context.Context, p *claudePrompt, v prompts.Verdict) prompts.Outcome {
	var calls claudeCalls
	for end := time.Now().Add(settleFor); time.Now().Before(end) && ctx.Err() == nil; time.Sleep(settleEvery) {
		if calls = callsOf(p.ask, p.Since); calls.ended() {
			break
		}
	}
	switch calls {
	case claudeCalls{hook: calls.hook}, claudeCalls{there: calls.there}, claudeCalls{open: 1}:
	default:
		return prompts.Given
	}
	switch {
	case calls.hook > 0, calls.open == 1 && v == prompts.Once: // it runs
		return prompts.Done
	case calls.there > 0, calls.open == 1: // it runs, although it was denied here
		return prompts.Already
	}
	return prompts.Given
}
