package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestAgentByIDIsOneAgentOrNone(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if _, err := st.TouchAgent(ctx, Agent{ID: "a@n", Label: "a", Harness: "h", Cwd: "/w"}, time.Now(), false); err != nil {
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
	s, _ := openTest(t)
	ctx := t.Context()
	root := string(filepath.Separator)
	dir := filepath.Join(root, "a_%界")
	add := func(id, path string, when time.Time) {
		t.Helper()
		if _, err := s.TouchAgent(ctx, Agent{ID: id, Label: id, Harness: "h", Cwd: path}, when, false); err != nil {
			t.Fatal(err)
		}
	}
	add("root", root, t0)
	add("b", dir, t0)
	add("a", dir, t0)
	add("empty", "", t0)
	check := func(path, id, want string) {
		t.Helper()
		a, ok, err := s.AgentForHook(ctx, "h", path, id)
		if err != nil || ok != (want != "") || a.ID != want {
			t.Fatalf("hook %q %q got %+v found %v err %v, want %q", path, id, a, ok, err, want)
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
	s, _ := openTest(t)
	ctx := t.Context()
	harness := Agent{ID: "agent@n", Label: "agent", Harness: "codex", Cwd: "old"}
	cli := Agent{ID: harness.ID, Label: harness.Label, Harness: "cli", Cwd: "shell"}
	if _, err := s.TouchAgent(ctx, harness, t0, false); err != nil {
		t.Fatal(err)
	}
	harness.Cwd = "new"
	start := make(chan struct{})
	done := make(chan error, 2)
	for _, a := range []Agent{harness, cli} {
		go func() {
			<-start
			_, err := s.TouchAgent(ctx, a, t0.Add(time.Second), a.Harness == "cli")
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
