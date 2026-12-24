package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestAgentByIDIsOneAgentOrNone(t *testing.T) {
	t.Parallel()
	st, err := Open(filepath.Join(t.TempDir(), "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if _, _, err := st.RegisterWith(ctx, "n", Agent{ID: "a@n", Label: "a", Harness: "h", Cwd: "/w"}, time.Now(), false, LevelAll, nil); err != nil {
		t.Fatal(err)
	}
	if a, ok, err := st.AgentByID(ctx, "a@n"); err != nil || !ok || a.Label != "a" || a.Harness != "h" || a.Cwd != "/w" {
		t.Fatalf("%+v %v %v", a, ok, err)
	}
	if _, ok, err := st.AgentByID(ctx, "b@n"); err != nil || ok {
		t.Fatalf("%v %v", ok, err)
	}
}

func TestHookMatchesLiteralDirectoriesAndBreaksTies(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := t.Context()
	root := string(filepath.Separator)
	dir := filepath.Join(root, "a_%界")
	add := func(id, path string, when time.Time) {
		t.Helper()
		if _, _, err := s.RegisterWith(ctx, "n", Agent{ID: id, Label: id, Harness: "h", Cwd: path}, when, false, LevelAll, nil); err != nil {
			t.Fatal(err)
		}
	}
	add("root", root, t0)
	add("b", dir, t0)
	add("a", dir, t0)
	add("empty", "", t0)
	check := func(path, id, want string) {
		t.Helper()
		var dirs []string
		for d := path; ; d = filepath.Dir(d) {
			dirs = append(dirs, d)
			if d == filepath.Dir(d) {
				break
			}
		}
		got, err := s.AgentsIn(ctx, "h", dirs)
		var a Agent
		for _, g := range got {
			if id == "" || g.ID == id {
				a = g
				break
			}
		}
		if err != nil || a.ID != want {
			t.Fatalf("hook %q %q got %+v err %v, want %q", path, id, a, err, want)
		}
	}
	check(dir, "", "a")
	check(dir, "b", "b")
	check(filepath.Join(root, "aXYZ界"), "", "root")
	check(filepath.Join(root, "A_%界"), "a", "")
	check(dir+"suffix", "a", "")
	check(dir, "empty", "")
	add("b", dir, t0.Add(time.Second))
	check(filepath.Join(dir, "child"), "", "b")
}

func TestConcurrentCLIRefreshKeepsHarnessRoute(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := t.Context()
	harness := Agent{ID: "agent@n", Label: "agent", Harness: "codex", Cwd: "old"}
	cli := Agent{ID: harness.ID, Label: harness.Label, Harness: "cli", Cwd: "shell"}
	if _, _, err := s.RegisterWith(ctx, "n", harness, t0, false, LevelAll, nil); err != nil {
		t.Fatal(err)
	}
	harness.Cwd = "new"
	start := make(chan struct{})
	done := make(chan error, 2)
	for _, a := range []Agent{harness, cli} {
		go func() {
			<-start
			_, _, err := s.RegisterWith(ctx, "n", a, t0.Add(time.Second), a.Harness == "cli", LevelAll, nil)
			done <- err
		}()
	}
	close(start)
	for range 2 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	got, ok, err := s.AgentByID(ctx, harness.ID)
	if err != nil || !ok || got.Harness != harness.Harness || got.Cwd != harness.Cwd {
		t.Fatalf("after concurrent refresh got %+v found %v: %v", got, ok, err)
	}
}

func TestRegistrationCommitsProfileAndInboxTogether(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := t.Context()
	a := Agent{ID: "reader@n", Label: "reader", Harness: "codex", Cwd: "first"}
	failed := errors.New("frontier unavailable")
	fail := func(*Reader) (map[[2]string]bool, error) { return nil, failed }
	before, inbox := s.Changes(), s.InboxChanges()
	if _, fresh, err := s.RegisterWith(ctx, "n", a, t0, false, LevelAll, fail); !errors.Is(err, failed) || fresh {
		t.Fatalf("failed registration fresh=%t: %v", fresh, err)
	}
	if _, ok, err := s.AgentByID(ctx, a.ID); err != nil || ok {
		t.Fatalf("failed registration left a profile: found=%t err=%v", ok, err)
	}
	if s.Changes() != before || s.InboxChanges() != inbox {
		t.Fatal("failed registration changed store versions")
	}
	if _, fresh, err := s.RegisterWith(ctx, "n", a, t0, false, LevelAll, nil); err != nil || !fresh {
		t.Fatalf("retry fresh=%t: %v", fresh, err)
	}
	if s.Changes() != before+1 || s.InboxChanges() != before+1 {
		t.Fatal("first registration must commit once and invalidate inboxes")
	}

	a.Cwd = "second"
	if _, fresh, err := s.RegisterWith(ctx, "n", a, t0.Add(time.Second), false, LevelAll, fail); err != nil || fresh {
		t.Fatalf("refresh fresh=%t: %v", fresh, err)
	}
	if got, ok, err := s.AgentByID(ctx, a.ID); err != nil || !ok || got.Cwd != a.Cwd {
		t.Fatalf("refresh got %+v: %v", got, err)
	}
	if s.Changes() != before+2 || s.InboxChanges() != before+1 {
		t.Fatal("refresh must commit once without invalidating inboxes")
	}
}
