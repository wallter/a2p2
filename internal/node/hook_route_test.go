package node

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

func BenchmarkHookRoute(b *testing.B) {
	e := newSurf(b)
	ctx := b.Context()
	dir := b.TempDir()
	for i := range 512 {
		label := fmt.Sprintf("reader-%d", i)
		agent := store.Agent{Label: label, ID: e.s.agentID(label, e.s.m.ID), Harness: "codex", Cwd: dir}
		if _, _, err := e.s.m.st.RegisterWith(ctx, e.s.m.ID, agent, time.Now(), false, store.LevelAll, nil); err != nil {
			b.Fatal(err)
		}
	}
	for _, label := range []string{"reader-1", ""} {
		b.Run("label="+label, func(b *testing.B) {
			for b.Loop() {
				as, err := e.s.AgentsFor(ctx, "codex", label, dir, false)
				if err != nil || len(as) == 0 || label != "" && as[0].Label != label {
					b.Fatal(as, err)
				}
			}
		})
	}
}

func TestHookRouteSurvivesCLIAndFollowsHarnessMoves(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := t.Context()
	dir := t.TempDir()
	nested := filepath.Join(dir, "child")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	sibling := dir + "-other"
	register := func(harness, label, path string) store.Agent {
		t.Helper()
		a, err := e.s.Register(ctx, harness, label, path)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	check := func(harness, label, path, want string) {
		t.Helper()
		as, err := e.s.AgentsFor(ctx, harness, label, path, false)
		if err != nil || len(as) > 1 || (len(as) == 1) != (want != "") || want != "" && as[0].Label != want {
			t.Fatalf("hook %q %q %q got %+v err %v, want %q", harness, label, path, as, err, want)
		}
	}
	register("codex", "reader", dir)
	register("codex", "nested", nested)
	check("codex", "", nested, "nested")
	check("codex", "reader", nested, "reader")
	check("codex", "reader", other, "")
	check("codex", "reader", sibling, "")
	check("codex", "absent", dir, "")
	check("other", "reader", dir, "")
	register("codex", "reader", other)
	a := register(CLIHarness, "reader", dir)
	if a.Harness != "codex" || a.Cwd != cleanDir(other) {
		t.Fatalf("CLI returned wrong route %+v", a)
	}
	check("codex", "reader", dir, "")
	check("codex", "reader", other, "reader")
	check("codex", "", other, "reader")
}

func TestAgentForFallsBackToCLIAgentOnlyWhenLabelGivenAndNoHarnessRoute(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := t.Context()
	dir := t.TempDir()
	if _, err := e.s.Register(ctx, CLIHarness, "worker", ""); err != nil {
		t.Fatal(err)
	}
	if as, err := e.s.AgentsFor(ctx, "claude", "worker", dir, false); err != nil || len(as) != 1 || as[0].Label != "worker" {
		t.Fatalf("explicit label with cwd: %+v err=%v", as, err)
	}
	if as, err := e.s.AgentsFor(ctx, "claude", "worker", "", false); err != nil || len(as) != 1 || as[0].Label != "worker" {
		t.Fatalf("explicit label without cwd: %+v err=%v", as, err)
	}
	if as, err := e.s.AgentsFor(ctx, "claude", "", dir, false); err != nil || len(as) != 0 {
		t.Fatalf("blank label matched CLI agent: %+v err=%v", as, err)
	}
	if as, err := e.s.AgentsFor(ctx, "claude", "missing", dir, false); err != nil || len(as) != 0 {
		t.Fatalf("unknown label matched: %+v err=%v", as, err)
	}
}

func BenchmarkRefreshAgent(b *testing.B) {
	e := newSurf(b)
	e.agent("reader")
	ctx := b.Context()
	dir := b.TempDir()
	before := e.st.Changes()
	for b.Loop() {
		if _, err := e.s.Register(ctx, "test", "reader", dir); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(e.st.Changes()-before)/float64(b.N), "writes/op")
}
