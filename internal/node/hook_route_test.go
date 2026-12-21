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
		if _, _, err := e.s.m.st.RegisterWith(ctx, e.s.m.ID, agent, time.Now(), false, nil); err != nil {
			b.Fatal(err)
		}
	}
	for _, label := range []string{"reader-1", ""} {
		b.Run("label="+label, func(b *testing.B) {
			for b.Loop() {
				a, ok, err := e.s.AgentFor(ctx, "codex", label, dir)
				if err != nil || !ok || label != "" && a.Label != label {
					b.Fatal(a, ok, err)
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
		a, found, err := e.s.AgentFor(ctx, harness, label, path)
		if err != nil || found != (want != "") || a.Label != want {
			t.Fatalf("hook %q %q %q got %+v found %v err %v, want %q", harness, label, path, a, found, err, want)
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
	if a, ok, err := e.s.AgentFor(ctx, "claude", "worker", dir); err != nil || !ok || a.Label != "worker" {
		t.Fatalf("explicit label with cwd: %+v ok=%v err=%v", a, ok, err)
	}
	if a, ok, err := e.s.AgentFor(ctx, "claude", "worker", ""); err != nil || !ok || a.Label != "worker" {
		t.Fatalf("explicit label without cwd: %+v ok=%v err=%v", a, ok, err)
	}
	if a, ok, err := e.s.AgentFor(ctx, "claude", "", dir); err != nil || ok {
		t.Fatalf("blank label matched CLI agent: %+v ok=%v err=%v", a, ok, err)
	}
	if a, ok, err := e.s.AgentFor(ctx, "claude", "missing", dir); err != nil || ok {
		t.Fatalf("unknown label matched: %+v ok=%v err=%v", a, ok, err)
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
