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
	a, _, err := s.m.register(ctx, store.Agent{ID: s.agentID(label, s.m.ID), Label: label, Harness: harness, Cwd: cwd}, def)
	if err != nil {
		return store.Agent{}, err
	}
	s.act.set(a.ID, a.LastSeen)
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
	mu   sync.Mutex
	at   map[string]time.Time
	busy chan struct{}
	once sync.Once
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
	now := s.m.now()
	a := &s.act
	a.once.Do(func() { a.busy = make(chan struct{}, 1) })
	a.mu.Lock()
	if last, ok := a.at[id]; ok && now.Sub(last) < store.ActiveEvery {
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()
	select {
	case a.busy <- struct{}{}:
	default:
		return
	}
	go func() {
		defer func() { <-a.busy }()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := s.m.st.MarkActive(ctx, id, now, store.ActiveEvery); err == nil {
			a.set(id, now)
		}
	}()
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
