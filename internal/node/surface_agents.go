package node

import (
	"context"
	"path/filepath"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func LabelOf(harness, label, cwd string) string {
	if label == "" {
		label = core.CleanLabel(harness)
		if cwd = cleanDir(cwd); cwd != "" {
			label += "-" + filepath.Base(cwd)
		}
	}
	return core.CleanLabel(label)
}

func (s *Surface) Register(ctx context.Context, harness, label, cwd string) (store.Agent, error) {
	label = LabelOf(harness, label, cwd)
	harness, cwd = core.CleanLabel(harness), cleanDir(cwd)

	if IsPerson(label) && (label != HumanLabel || harness != HumanLabel) {
		return store.Agent{}, userErr("the label %q is reserved for the person, in any case", HumanLabel)
	}
	if !core.ValidLabel(label) {
		return store.Agent{}, userErr("bad agent label %q", label)
	}
	def := store.LevelAddressed
	if IsPerson(label) {
		def = store.LevelAll
	}
	uses := !IsPerson(label) && s.UsesA2P2(ctx, label)
	a, _, err := s.m.register(ctx, store.Agent{ID: s.agentID(label, s.m.ID), Label: label, Harness: harness, Cwd: cwd}, def)
	if err != nil {
		return store.Agent{}, err
	}
	s.act.set(a.ID, a.LastSeen)
	if uses && a.Cwd != "" { // without a directory no hook finds it
		s.noteUse(a.ID)
	}
	return a, nil
}

const CLIHarness = "cli"

func cleanDir(dir string) string {
	if dir == "" {
		return ""
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}
	return filepath.Clean(dir)
}

type activeMarks struct {
	mu          sync.Mutex
	at          map[string]time.Time
	pending     map[string]time.Time
	uses        map[string]bool // agents to store as users of a2p2 (agentused.go)
	running     bool
	closed      bool
	ctx         context.Context
	cancel      context.CancelFunc
	wg          sync.WaitGroup
	beforeWrite func()
}

const maxActiveMarks = 1024

func (a *activeMarks) set(id string, t time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.at == nil || len(a.at) >= maxActiveMarks {
		a.at = map[string]time.Time{}
	}
	a.at[id] = t
}

func (s *Surface) MarkActive(id string) {
	label, err := s.label(id)
	if err != nil {
		return
	}
	id = s.agentID(label, s.m.ID)
	if s.board.used(label) {
		s.noteUse(id)
	}
	now := s.m.now()
	a := &s.act
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	if last, ok := a.at[id]; ok && now.Sub(last) < store.ActiveEvery {
		a.mu.Unlock()
		return
	}
	if a.pending == nil {
		a.pending = map[string]time.Time{}
	}
	if prev, ok := a.pending[id]; ok {
		if now.After(prev) {
			a.pending[id] = now
		}
	} else if len(a.pending) < maxActiveMarks {
		a.pending[id] = now
	}
	s.startDrain()
	a.mu.Unlock()
}

// startDrain has the pending marks written, with act.mu held.
func (s *Surface) startDrain() {
	a := &s.act
	if a.running {
		return
	}
	if a.ctx == nil {
		a.ctx, a.cancel = context.WithCancel(context.Background())
	}
	a.running = true
	a.wg.Add(1)
	go s.drainActive(a.ctx)
}

func (a *activeMarks) stale(id string, at time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	last, ok := a.at[id]
	return ok && at.Sub(last) < store.ActiveEvery
}

func (a *activeMarks) advance(id string, t time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.at == nil || len(a.at) >= maxActiveMarks {
		a.at = map[string]time.Time{}
	}
	if last, ok := a.at[id]; ok && t.Sub(last) < store.ActiveEvery {
		return
	}
	a.at[id] = t
}

func (s *Surface) drainActive(base context.Context) {
	a := &s.act
	defer a.wg.Done()
	for {
		a.mu.Lock()
		if a.closed || len(a.pending) == 0 && len(a.uses) == 0 {
			a.running = false
			a.mu.Unlock()
			return
		}
		batch, uses := a.pending, a.uses
		a.pending, a.uses = nil, nil
		hook := a.beforeWrite
		a.mu.Unlock()
		for id, at := range batch {
			if base.Err() != nil {
				a.mu.Lock()
				a.running = false
				a.mu.Unlock()
				return
			}
			if a.stale(id, at) {
				continue
			}
			if hook != nil {
				hook()
			}
			ctx, cancel := context.WithTimeout(base, time.Second)
			err := s.m.st.MarkActive(ctx, id, at, store.ActiveEvery)
			cancel()
			if err == nil {
				a.advance(id, at)
			}
		}
		for id := range uses {
			s.storeUse(base, id)
		}
	}
}

func (s *Surface) Close() {
	if s == nil {
		return
	}
	a := &s.act
	a.mu.Lock()
	a.closed = true
	a.pending = nil
	cancel := a.cancel
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	a.wg.Wait()
}

func (s *Surface) Agents(ctx context.Context) ([]store.Agent, error) { return s.m.st.Agents(ctx) }

func (s *Surface) LocalAgent(ctx context.Context, label string) (*store.Agent, error) {
	if !core.ValidLabel(label) {
		return nil, userErr("expected a local agent label")
	}
	a, found, err := s.m.st.AgentByID(ctx, s.agentID(label, s.m.ID))
	if err != nil || !found {
		return nil, err
	}
	ids, err := s.ids(ctx, nil)
	if err != nil {
		return nil, err
	}
	a.ID = ids.agent(a.Label, s.m.ID)
	a.Listening = s.board.Listening(a.Label)
	a.Cwd = ""
	return &a, nil
}

func (s *Surface) AgentFor(ctx context.Context, harness, label, cwd string) (store.Agent, bool, error) {
	harness, cwd = core.CleanLabel(harness), cleanDir(cwd)
	var id string
	if label != "" {
		label = core.CleanLabel(label)
		id = s.agentID(label, s.m.ID)
	}
	a, found, err := s.m.st.AgentForHook(ctx, harness, cwd, id)
	if err != nil || found || id == "" {
		return a, found, err
	}
	a, found, err = s.m.st.AgentByID(ctx, id)
	if err != nil || !found || a.Harness != CLIHarness || a.Cwd != "" {
		return store.Agent{}, false, err
	}
	return a, true, nil
}
