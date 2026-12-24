package node

import (
	"context"
	"maps"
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
	a, _, err := s.m.register(ctx, store.Agent{ID: s.agentID(label, s.m.ID), Label: label, Harness: harness, Cwd: cwd}, def)
	if err != nil {
		return store.Agent{}, err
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

// activeMarks holds when each local agent last made a call in its own name,
// and writes that to the store in the background.
type activeMarks struct {
	mu          sync.Mutex
	marks       map[string]activeMark // by agent ID
	running     bool
	closed      bool
	ctx         context.Context
	cancel      context.CancelFunc
	wg          sync.WaitGroup
	beforeWrite func()
}

type activeMark struct {
	called, stored time.Time
	queued         bool // called is to be written
}

const (
	maxActiveMarks = 1024
	closeMarksFor  = time.Second
)

func (s *Surface) MarkActive(id string) {
	label, err := s.label(id)
	if err != nil {
		return
	}
	id = s.agentID(label, s.m.ID)
	now := s.m.now()
	a := &s.act
	a.mu.Lock()
	defer a.mu.Unlock()
	m, known := a.marks[id]
	if a.closed || !known && !a.room() {
		return
	}
	if now.After(m.called) {
		m.called = now
	}
	m.queued = m.queued || now.Sub(m.stored) >= store.ActiveEvery
	a.marks[id] = m
	if m.queued && !a.running {
		if a.ctx == nil {
			a.ctx, a.cancel = context.WithCancel(context.Background())
		}
		a.running = true
		a.wg.Add(1)
		go s.drainActive(a.ctx)
	}
}

// room makes place for one more mark. It drops what the store knows already.
func (a *activeMarks) room() bool {
	if a.marks == nil {
		a.marks = map[string]activeMark{}
	}
	if len(a.marks) >= maxActiveMarks {
		maps.DeleteFunc(a.marks, func(_ string, m activeMark) bool { return !m.queued })
	}
	return len(a.marks) < maxActiveMarks
}

func (a *activeMarks) calledAt(id string) time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.marks[id].called
}

// next returns a mark to write. Without one, or after the end, the writer stops.
func (a *activeMarks) next(base context.Context) (string, time.Time, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if base.Err() == nil {
		for id, m := range a.marks {
			if m.queued {
				return id, m.called, true
			}
		}
	}
	a.running = false
	return "", time.Time{}, false
}

func (s *Surface) drainActive(base context.Context) {
	a := &s.act
	defer a.wg.Done()
	for {
		id, at, ok := a.next(base)
		if !ok {
			return
		}
		if a.beforeWrite != nil {
			a.beforeWrite()
		}
		ctx, cancel := context.WithTimeout(base, time.Second)
		err := s.m.st.MarkActive(ctx, id, at, store.ActiveEvery)
		cancel()
		a.mu.Lock()
		m := a.marks[id]
		m.queued = false // after a failure the next call queues it again
		if err == nil {
			m.stored = at
		}
		a.marks[id] = m
		a.mu.Unlock()
	}
}

// Close writes the marks still queued, for at most closeMarksFor.
func (s *Surface) Close() {
	if s == nil {
		return
	}
	a := &s.act
	a.mu.Lock()
	a.closed = true
	cancel := a.cancel
	a.mu.Unlock()
	if cancel != nil {
		defer cancel()
		defer time.AfterFunc(closeMarksFor, cancel).Stop()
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
