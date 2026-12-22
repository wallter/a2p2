package node

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// Which agent a folder belongs to (D200): one rule for a shell's commands and
// for the hooks. An agent of the same harness registered in the folder or in one
// above it counts, the nearest first, but none above the folder that holds .git.

// projectDirs returns dir and its parents up to the one that holds .git, and the
// project folder: that one, or dir itself outside a repository.
func projectDirs(dir string) (dirs []string, project string) {
	dir = cleanDir(dir)
	if dir == "" {
		return nil, ""
	}
	for d := dir; ; d = filepath.Dir(d) {
		dirs = append(dirs, d)
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return dirs, d
		}
		if d == filepath.Dir(d) {
			return dirs, dir
		}
	}
}

func (s *Surface) agentsHere(ctx context.Context, harness, cwd string) ([]store.Agent, string, error) {
	dirs, project := projectDirs(cwd)
	here, err := s.m.st.AgentsIn(ctx, core.CleanLabel(harness), dirs)
	return here, project, err
}

// RegisterShell registers the agent a shell in cwd acts as. Without a label it
// is the one registered here, such as by its MCP server under another name; with
// several in use it refuses. newHere reports that there was none.
func (s *Surface) RegisterShell(ctx context.Context, harness, label, cwd string) (a store.Agent, newHere bool, err error) {
	here, dir, err := s.agentsHere(ctx, harness, cwd)
	if err != nil {
		return store.Agent{}, false, err
	}
	if label == "" && len(here) > 0 {
		one, err := oneOf(here, s.m.now())
		if err != nil {
			return store.Agent{}, false, err
		}
		label, dir = one.Label, one.Cwd
	} else if label == "" {
		newHere = true
	} else if i := slices.IndexFunc(here, func(a store.Agent) bool { return a.Label == core.CleanLabel(label) }); i >= 0 {
		dir = here[i].Cwd // a shell in a subfolder does not move the agent
	}
	a, err = s.Register(ctx, harness, label, dir)
	return a, newHere, err
}

// oneOf picks among the agents of the nearest folder. One that was not used for
// IdleAfter counts only when no other is in use.
func oneOf(here []store.Agent, now time.Time) (store.Agent, error) {
	var all, used []store.Agent
	for _, a := range here {
		if a.Cwd != here[0].Cwd {
			break
		}
		all = append(all, a)
		if now.Sub(a.LastSeen) < IdleAfter || now.Sub(a.LastActive) < IdleAfter {
			used = append(used, a)
		}
	}
	if len(used) > 0 {
		all = used
	}
	if len(all) == 1 {
		return all[0], nil
	}
	labels := make([]string, len(all))
	for i, a := range all {
		labels[i] = a.Label
	}
	slices.Sort(labels)
	return store.Agent{}, userErr("several agents use this folder (%s); give --as LABEL", strings.Join(labels, ", "))
}

// AgentFor finds the agent a hook acts for.
func (s *Surface) AgentFor(ctx context.Context, harness, label, cwd string) (store.Agent, bool, error) {
	here, _, err := s.agentsHere(ctx, harness, cwd)
	if err != nil {
		return store.Agent{}, false, err
	}
	if label == "" {
		if len(here) == 0 {
			return store.Agent{}, false, nil
		}
		return here[0], true, nil
	}
	id := s.agentID(core.CleanLabel(label), s.m.ID)
	if i := slices.IndexFunc(here, func(a store.Agent) bool { return a.ID == id }); i >= 0 {
		return here[i], true, nil
	}
	a, found, err := s.m.st.AgentByID(ctx, id)
	if err != nil || !found || a.Harness != CLIHarness || a.Cwd != "" {
		return store.Agent{}, false, err
	}
	return a, true, nil
}
