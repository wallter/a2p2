package node

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type folders struct {
	t    *testing.T
	e    *surfEnv
	root string
}

func newFolders(t *testing.T) folders {
	return folders{t: t, e: newSurf(t), root: cleanDir(t.TempDir())}
}

func (f folders) dir(path string) string {
	f.t.Helper()
	p := filepath.Join(f.root, path)
	if err := os.MkdirAll(p, 0o700); err != nil {
		f.t.Fatal(err)
	}
	return p
}

// repo makes path a repository; a worktree has a .git file.
func (f folders) repo(path string, worktree bool) string {
	f.t.Helper()
	p := f.dir(path)
	git := filepath.Join(p, ".git")
	var err error
	if worktree {
		err = os.WriteFile(git, []byte("gitdir: elsewhere\n"), 0o600)
	} else {
		err = os.Mkdir(git, 0o700)
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

func (f folders) mcp(harness, label, dir string) {
	f.t.Helper()
	if _, err := f.e.s.Register(f.t.Context(), harness, label, dir); err != nil {
		f.t.Fatal(err)
	}
}

func (f folders) shell(harness, label, dir, want, wantDir string, wantNew bool) {
	f.t.Helper()
	a, fresh, err := f.e.s.RegisterShell(f.t.Context(), harness, label, dir, false)
	if err != nil {
		f.t.Fatal(err)
	}
	if a.Label != want || a.Cwd != wantDir || fresh != wantNew {
		f.t.Fatalf("shell in %s: %s at %s new %v, want %s at %s new %v", dir, a.Label, a.Cwd, fresh, want, wantDir, wantNew)
	}
}

func (f folders) hook(harness, label, dir string, want ...string) {
	f.t.Helper()
	as, err := f.e.s.AgentsFor(f.t.Context(), harness, label, dir, false)
	var got []string
	for _, a := range as {
		got = append(got, a.Label)
	}
	if err != nil || !slices.Equal(got, want) {
		f.t.Fatalf("hook %q in %s: %q %v, want %q", label, dir, got, err, want)
	}
}

func TestAShellInASubfolderActsAsTheAgentOfItsProject(t *testing.T) {
	t.Parallel()
	f := newFolders(t)
	proj := f.repo("proj", false)
	sub := f.dir("proj/a/b")
	f.mcp("claude", "", proj)
	f.shell("claude", "", sub, "claude-proj", proj, false)
	f.shell("claude", "claude-proj", sub, "claude-proj", proj, false)
	f.hook("claude", "", sub, "claude-proj")
}

func TestAShellInAFolderNobodyUsedIsNamedAfterTheProjectNotTheSubfolder(t *testing.T) {
	t.Parallel()
	f := newFolders(t)
	proj := f.repo("proj", false)
	f.shell("claude", "", f.dir("proj/sub"), "claude-proj", proj, true)
	f.shell("claude", "", proj, "claude-proj", proj, false)
}

func TestAShellInANewRepositoryBelowARegisteredFolderIsNotThatAgent(t *testing.T) {
	t.Parallel()
	f := newFolders(t)
	f.mcp("claude", "", f.dir("work"))
	repo := f.repo("work/fresh", false)
	sub := f.dir("work/fresh/sub")
	f.hook("claude", "", sub)
	f.hook("claude", "claude-work", sub)
	f.shell("claude", "", sub, "claude-fresh", repo, true)
}

func TestAShellInAGitWorktreeIsItsOwnProject(t *testing.T) {
	t.Parallel()
	f := newFolders(t)
	proj := f.repo("proj", false)
	f.mcp("claude", "", proj)
	tree := f.repo("proj/trees/w1", true)
	f.hook("claude", "", tree)
	f.shell("claude", "", tree, "claude-w1", tree, true)
}

func TestAShellOutsideAnyRepositoryUsesTheNearestRegisteredFolder(t *testing.T) {
	t.Parallel()
	f := newFolders(t)
	top, near := f.dir("top"), f.dir("top/near")
	f.mcp("claude", "", top)
	f.mcp("claude", "", near)
	f.shell("claude", "", f.dir("top/near/x"), "claude-near", near, false)
	f.shell("claude", "", f.dir("top/other"), "claude-top", top, false)
	lone := f.dir("lone")
	f.shell("claude", "", lone, "claude-lone", lone, true)
}

func TestTwoHarnessesInOneFolderKeepTheirOwnAgents(t *testing.T) {
	t.Parallel()
	f := newFolders(t)
	proj := f.repo("proj", false)
	f.mcp("claude", "", proj)
	f.mcp("codex", "helper", proj)
	f.shell("claude", "", proj, "claude-proj", proj, false)
	f.shell("codex", "", proj, "helper", proj, false)
	f.hook("codex", "", proj, "helper")
}

func TestAShellReachingAFolderThroughASymlinkActsAsItsAgent(t *testing.T) {
	t.Parallel()
	f := newFolders(t)
	proj := f.repo("proj", false)
	f.dir("proj/sub")
	link := filepath.Join(f.root, "link")
	if err := os.Symlink(proj, link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	f.mcp("claude", "lead", link)
	f.shell("claude", "", filepath.Join(link, "sub"), "lead", proj, false)
	f.hook("claude", "", filepath.Join(link, "sub"), "lead")
}

func TestAShellUsesTheNameAnMCPServerOfItsFolderRegistered(t *testing.T) {
	t.Parallel()
	f := newFolders(t)
	proj := f.repo("proj", false)
	f.mcp("claude", "lead", proj)
	f.shell("claude", "", proj, "lead", proj, false)
}

func TestWithSeveralNamesInAFolderAShellAsksForAs(t *testing.T) {
	t.Parallel()
	f := newFolders(t)
	proj := f.repo("proj", false)
	now := f.e.s.m.now()
	f.e.s.m.now = func() time.Time { return now }
	f.mcp("claude", "", proj)
	f.mcp("claude", "lead", proj)
	_, _, err := f.e.s.RegisterShell(t.Context(), "claude", "", proj, false)
	if err == nil || !strings.Contains(err.Error(), "claude-proj, lead") || !strings.Contains(err.Error(), "--as") {
		t.Fatalf("two names: %v", err)
	}
	f.shell("claude", "lead", proj, "lead", proj, false)
	// A name not used for IdleAfter does not count.
	now = now.Add(IdleAfter + time.Hour)
	f.mcp("claude", "lead", proj)
	f.shell("claude", "", proj, "lead", proj, false)
}

func TestAHookInAFolderOfTwoSessionsWithoutNamesActsForNeither(t *testing.T) {
	t.Parallel()
	f := newFolders(t)
	proj := f.repo("proj", false)
	sub := f.dir("proj/a/b")
	now := f.e.s.m.now()
	f.e.s.m.now = func() time.Time { return now }
	f.mcp("claude", "", proj)
	f.mcp("claude", "lead", proj)
	f.mcp("codex", "other-tool", proj)
	f.hook("claude", "", proj, "claude-proj", "lead")
	f.hook("claude", "", sub, "claude-proj", "lead")
	f.hook("claude", "lead", sub, "lead")
	f.hook("codex", "", sub, "other-tool")
	f.mcp("claude", "nested", sub)
	f.hook("claude", "", sub, "nested")
	// One not used for IdleAfter does not count, unless none is in use.
	now = now.Add(IdleAfter + time.Hour)
	f.hook("claude", "", proj, "claude-proj", "lead")
	f.mcp("claude", "lead", proj)
	f.hook("claude", "", proj, "lead")
}
