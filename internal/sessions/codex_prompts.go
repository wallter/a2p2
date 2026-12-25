package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/prompts"
)

const (
	codexLookAgain = 30 * time.Second // for a server that was not there
	// codexSettle is how long after an answer Codex may take to say that the
	// command was declined, which tells whose answer counted.
	codexSettle = time.Second
	// codexStay is how long a thread is followed after its last prompt.
	codexStay = 3 * time.Second
)

// codexPrompts watches the servers of all configuration folders (codex_watch.go)
// and shows their prompts as one list.
type codexPrompts struct {
	codex
	settle, stay time.Duration // codexSettle and codexStay, but in tests

	mu      sync.Mutex
	set     func([]prompts.Prompt)
	servers []*codexLink // that are watched now
}

// codexAsk is one open request for approval.
type codexAsk struct {
	prompt       prompts.Prompt
	thread, item string
	request      json.RawMessage // the ID that the answer repeats

	answering bool          // Answer has it and takes it away; the two below are for it
	resolved  chan struct{} // closed when Codex has an answer, ours or another
	ended     chan string   // the status in which its command ended; has room for one
}

func (c *codexPrompts) Harness() string { return c.name() }

func (c *codexPrompts) Run(ctx context.Context, set func([]prompts.Prompt)) error {
	ctx, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer stop()
	c.mu.Lock()
	c.set = set
	c.mu.Unlock()

	type end struct {
		home string
		err  error
	}
	ended := make(chan end)
	watched := map[string]bool{}
	look := func() {
		for _, home := range c.p.configs(".codex", "CODEX_HOME", "codex.json") {
			if watched[home] {
				continue
			}
			watched[home] = true
			wg.Go(func() {
				err := c.watch(ctx, home)
				select {
				case ended <- end{home, err}:
				case <-ctx.Done():
				}
			})
		}
	}
	again := time.NewTicker(codexLookAgain)
	defer again.Stop()
	look()
	last := errNotInstalled
	for len(watched) > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case e := <-ended:
			delete(watched, e.home)
			if last == errNotInstalled || !errors.Is(e.err, errNotRunning) {
				last = e.err
			}
		case <-again.C:
			look()
		}
	}
	return last
}

func (c *codexPrompts) watch(ctx context.Context, home string) error {
	conn, err := dialCodex(ctx, home)
	if err != nil {
		return err
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	if err := conn.SetDeadline(time.Now().Add(askFor)); err != nil {
		return errNotRunning
	}
	rpc, unreadable, err := openCodex(conn)
	if err != nil {
		return err
	}
	s := &codexLink{of: c, rpc: rpc, gone: make(chan struct{}), threads: map[string]*codexWatched{},
		asks: map[string]*codexAsk{}, answered: map[string]bool{}}
	rpc.news = s.hear
	c.mu.Lock()
	c.servers = append(c.servers, s)
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		close(s.gone)
		if len(s.asks) > 0 {
			c.show(slices.Collect(maps.Keys(s.asks))...)
		}
		c.servers = slices.DeleteFunc(c.servers, func(o *codexLink) bool { return o == s })
	}()
	err = s.follow()
	var broken *net.OpError
	switch {
	case errors.Is(err, os.ErrDeadlineExceeded):
		return errSlow
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.As(err, &broken):
		return errNotRunning
	}
	return unreadable
}

// show gives the list to the Board. Those that are named were lost, not
// answered. It is called with c.mu held, so that lists arrive in order.
func (c *codexPrompts) show(lost ...string) {
	var open []prompts.Prompt
	for _, s := range c.servers {
		for id, a := range s.asks {
			p := a.prompt
			p.Lost = slices.Contains(lost, id)
			open = append(open, p)
		}
	}
	c.set(open)
}

func (c *codexPrompts) Answer(ctx context.Context, id string, v prompts.Verdict) (prompts.Outcome, error) {
	c.mu.Lock()
	var s *codexLink
	var a *codexAsk
	as := prompts.Gone
	for _, on := range c.servers {
		if on.answered[id] {
			as = prompts.Already
		}
		if ask := on.asks[id]; ask != nil {
			s, a = on, ask
		}
	}
	if a == nil || a.answering {
		c.mu.Unlock()
		return as, nil
	}
	decision := map[prompts.Verdict]string{prompts.Once: "accept", prompts.Deny: "decline"}[v]
	if decision == "" || v == prompts.Once && !a.prompt.Whole {
		c.mu.Unlock()
		return "", prompts.ErrNotWhole
	}
	a.answering = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		s.done(id)
	}()

	if s.rpc.ws.send(map[string]any{"id": a.request, "result": map[string]string{"decision": decision}}) != nil {
		return "", errNoAnswer
	}
	// The two come in either order. The end of the command says enough.
	status, over := "", false
	select {
	case <-a.resolved:
	case status = <-a.ended:
		over = true
	case <-s.gone:
		return "", errNoAnswer
	case <-ctx.Done():
		return "", errNoAnswer
	}
	// Codex ignores a second answer without a word: what became of the command
	// tells which one counted.
	if !over {
		settle := time.NewTimer(c.settle)
		defer settle.Stop()
		select {
		case status = <-a.ended:
		case <-settle.C:
		case <-ctx.Done():
		}
	}
	if (status == "declined") != (v == prompts.Deny) {
		return prompts.Already, nil
	}
	return prompts.Done, nil
}
