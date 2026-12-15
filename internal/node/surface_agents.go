package node

// The agents of this machine: registering them, their labels and when each was last active.

import (
	"context"
	"path/filepath"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// ---- agents ----

// LabelOf is the label an agent gets that registers with these: its own,
// or harness and the name of its directory.
func LabelOf(harness, label, cwd string) string {
	if label == "" {
		label = core.CleanLabel(harness)
		if cwd = cleanDir(cwd); cwd != "" {
			label += "-" + filepath.Base(cwd)
		}
	}
	return core.CleanLabel(label)
}

// Register announces a local agent and returns its identity. The label
// defaults to "<harness>-<directory name>", so the same harness in the same
// project gets the same mailbox across sessions.
func (s *Surface) Register(ctx context.Context, harness, label, cwd string) (store.Agent, error) {
	label = LabelOf(harness, label, cwd)
	harness, cwd = core.CleanLabel(harness), cleanDir(cwd)
	// The person's label is reserved in any case: only the person's own
	// path (harness human, label human) registers it (F42).
	if IsPerson(label) && (label != HumanLabel || harness != HumanLabel) {
		return store.Agent{}, userErr("the label %q is reserved for the person, in any case", HumanLabel)
	}
	if !core.ValidLabel(label) {
		return store.Agent{}, userErr("bad agent label %q", label)
	}
	a, _, err := s.m.register(ctx, store.Agent{ID: s.agentID(label, s.m.ID), Label: label, Harness: harness, Cwd: cwd})
	if err != nil {
		return store.Agent{}, err
	}
	s.act.set(a.ID, a.LastSeen)
	return a, nil
}

// CLIHarness is the harness the CLI registers as for `--as LABEL`.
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

// activeMarks remembers, per agent id as stored, when its last-active time
// was last written by this process, so a call within a minute of that costs
// no database access at all (D77).
type activeMarks struct {
	mu   sync.Mutex
	at   map[string]time.Time
	busy chan struct{} // one write at a time; a call that finds it taken skips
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

// MarkActive records that a call named agent id (D77). A fresh mark in
// memory ends it at once. Otherwise one write goes out in the background,
// bounded to a second, so a read never waits for the database's write
// lock; a failed or skipped write is tried again by the next call. The id
// may be written with the short or the full machine key.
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

// Agents lists local agents, most recently seen first.
func (s *Surface) Agents(ctx context.Context) ([]store.Agent, error) { return s.m.st.Agents(ctx) }

// LocalAgent looks up an exact registered label without touching its
// activity. Use the same display ID as peers even on a short-ID collision.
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

// AgentFor finds the agent a harness hook speaks for: same harness, and the
// hook's directory is the agent's directory or inside it. Deepest wins. A
// label, when the hook knows its session's name (A2P2_NAME), restricts the
// match to the agent of that label: two sessions that share a harness and a
// directory are told apart by it (issue 9). With no label, equal directories
// keep the first in list order, the most recently seen.
func (s *Surface) AgentFor(ctx context.Context, harness, label, cwd string) (store.Agent, bool, error) {
	harness, cwd = core.CleanLabel(harness), cleanDir(cwd)
	var id string
	if label != "" {
		label = core.CleanLabel(label)
		id = s.agentID(label, s.m.ID)
	}
	return s.m.st.AgentForHook(ctx, harness, cwd, id)
}
