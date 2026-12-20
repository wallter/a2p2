package node

import (
	"strings"
	"testing"
)

func branchFixture(t testing.TB, n int, chain bool) (*surfEnv, []string) {
	t.Helper()
	e := newSurf(t)
	a, b := e.agent("alice"), e.agent("bob")
	root := e.send(SendInput{Agent: a, Text: "root"})
	branch := e.send(SendInput{Agent: b, Text: "branch", ReplyTo: root.ID})
	ids := []string{branch.ID}
	body := strings.Repeat("x", 1024)
	parent := branch.ID
	for i := 1; i < n; i++ {
		next := e.send(SendInput{Agent: a, Text: body, ReplyTo: parent})
		ids = append(ids, next.ID)
		if chain {
			parent = next.ID
		}
	}
	return e, ids
}

func BenchmarkBranchPage(b *testing.B) {
	for _, shape := range []string{"wide", "deep"} {
		b.Run(shape, func(b *testing.B) {
			e, ids := branchFixture(b, 512, shape == "deep")
			reader := e.agent("reader")
			opts := threadBudget(ids[0], ids[255])
			ctx := b.Context()
			b.ReportAllocs()
			for b.Loop() {
				if es, more, err := e.s.ViewPage(ctx, reader, opts); err != nil || !more || len(es) != 3 || es[0].ID != ids[256] {
					b.Fatalf("got %d, more=%v: %v", len(es), more, err)
				}
			}
		})
	}
}

func TestBranchPageDecodesOnlyTheVisibleWindowAndLookahead(t *testing.T) {
	t.Parallel()
	for _, shape := range []string{"wide", "deep"} {
		t.Run(shape, func(t *testing.T) {
			e, ids := branchFixture(t, 96, shape == "deep")
			checkPageWindow(t, e, ids)
		})
	}
}

func TestBranchPageRequiresReachableAnchor(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	a := e.agent("alice")
	root := e.send(SendInput{Agent: a, Text: "root"})
	reply := func(parent string) string {
		return e.send(SendInput{Agent: a, Text: "reply", ReplyTo: parent}).ID
	}
	before := reply(root.ID)
	start := reply(root.ID)
	mid := reply(start)
	end := reply(mid)
	after := reply(root.ID)
	e.send(SendInput{Agent: a, Replaces: mid})
	reader := e.agent("reader")
	for _, id := range []string{before, mid, after} {
		if _, _, err := e.s.ViewPage(t.Context(), reader, threadBudget(start, id)); !isUser(err) || !strings.Contains(err.Error(), "not in this thread") {
			t.Fatalf("invalid anchor %s: %v", id, err)
		}
	}
	got, more, err := e.s.ViewPage(t.Context(), reader, threadBudget(start, start))
	if err != nil || more || len(got) != 1 || got[0].ID != end {
		t.Fatalf("through withdrawn parent: %v more=%v: %v", got, more, err)
	}
}
