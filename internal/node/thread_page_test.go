package node

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func threadFixture(t testing.TB, n int) (*surfEnv, []string) {
	t.Helper()
	e := newSurf(t)
	a, b := e.agent("alice"), e.agent("bob")
	root := e.send(SendInput{Agent: a, Text: "root"})
	ids := []string{root.ID}
	body := strings.Repeat("x", 1024)
	for i := 1; i < n; i++ {
		author := a
		if i%2 == 1 {
			author = b
		}
		ids = append(ids, e.send(SendInput{Agent: author, Text: body, ReplyTo: root.ID}).ID)
	}
	return e, ids
}

func threadBudget(root, after string) ViewOpts {
	return ViewOpts{
		Thread: root, After: after, MaxBytes: 4096,
		MinEntryBytes: func(e Entry) int { return 64 + len(e.Text) },
		Fit: func(es []Entry, budget int) (int, int) {
			return FitPage(len(es), budget, func(n int) int { return threadSize(es[:n], n < len(es)) })
		},
	}
}

func threadSize(es []Entry, partial bool) int {
	size := 120
	if partial {
		size += 50
	}
	for _, e := range es {
		size += 150 + len(e.Text)
	}
	return size
}

func BenchmarkLongThread(b *testing.B) {
	e, ids := threadFixture(b, 512)
	reader := e.agent("reader")
	ctx := b.Context()
	for _, tc := range []struct{ name, after string }{{"start", ""}, {"middle", ids[255]}, {"tail", ids[508]}} {
		b.Run(tc.name, func(b *testing.B) {
			opts := threadBudget(ids[0], tc.after)
			b.ReportAllocs()
			for b.Loop() {
				if es, _, err := e.s.ViewPage(ctx, reader, opts); err != nil || len(es) < 3 {
					b.Fatalf("got %d: %v", len(es), err)
				}
			}
		})
	}
	b.Run("full", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if es, err := e.s.Thread(ctx, reader, ids[0], ""); err != nil || len(es) != len(ids) {
				b.Fatalf("got %d: %v", len(es), err)
			}
		}
	})
	b.Run("recipients", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if to, _, err := e.s.participants(ctx, e.s.LocalRoom(), "reader", ids[511], false); err != nil || len(to) != 2 {
				b.Fatalf("%v: %v", to, err)
			}
		}
	})
}

func TestThreadPageDecodesOnlyTheVisibleWindowAndLookahead(t *testing.T) {
	t.Parallel()
	e, ids := threadFixture(t, 96)
	checkPageWindow(t, e, ids)
}

func checkPageWindow(t *testing.T, e *surfEnv, ids []string) {
	t.Helper()
	reader := e.agent("reader")
	var kept int
	e.s.m.keepHook = func() { kept++ }
	defer func() { e.s.m.keepHook = nil }()
	for _, i := range []int{0, 48, 92, 95} {
		kept = 0
		got, more, err := e.s.ViewPage(t.Context(), reader, threadBudget(ids[0], ids[i]))
		if err != nil || len(got) != min(3, len(ids)-i-1) || more != (i+4 < len(ids)) {
			t.Fatalf("after %d: %d entries, more=%v: %v", i, len(got), more, err)
		}
		for j, x := range got {
			if x.ID != ids[i+1+j] {
				t.Fatalf("after %d entry %d: %s", i, j, x.ID)
			}
		}
		if kept > 10 {
			t.Errorf("after %d: decoded %d records for %d messages", i, kept, len(got))
		}
	}
}

func TestThreadPagesMatchFullReadsAfterEditsAndWithdrawals(t *testing.T) {
	t.Parallel()
	e, ids := threadFixture(t, 12)
	a := e.agent("alice")
	reader := e.agent("reader")
	e.send(SendInput{Agent: a, Replaces: ids[2], Text: "corrected"})
	e.send(SendInput{Agent: a, Replaces: ids[4]})
	e.send(SendInput{Agent: a, ReplyTo: ids[2], Text: "nested"})
	other := e.send(SendInput{Agent: a, Text: "unrelated"})
	for _, id := range []string{ids[0], ids[2]} {
		all, err := e.s.Thread(t.Context(), reader, id, "")
		if err != nil || len(all) < 2 {
			t.Fatalf("full read: %d: %v", len(all), err)
		}
		for i := 0; i <= len(all); i++ {
			after := ""
			if i > 0 {
				after = ShortID(all[i-1].ID)
			}
			opts := threadBudget(ShortID(id), after)
			got, more, err := e.s.ViewPage(t.Context(), reader, opts)
			want := all[i:]
			n, _ := FitPage(len(want), opts.MaxBytes, func(n int) int { return threadSize(want[:n], n < len(want)) })
			if err != nil || more != (n < len(want)) || len(got) != n || n > 0 && !reflect.DeepEqual(got, want[:n]) {
				t.Fatalf("page after %d of %d: %d entries, want %d, more=%v: %v", i, len(all), len(got), n, more, err)
			}
			if i > 0 {
				rest, err := e.s.Thread(t.Context(), reader, id, after)
				if err != nil || len(rest) != len(want) || len(rest) > 0 && !reflect.DeepEqual(rest, want) {
					t.Fatalf("suffix after %d: %d entries: %v", i, len(rest), err)
				}
			}
		}
	}
	for _, after := range []string{ids[4], other.ID} {
		if _, _, err := e.s.ViewPage(t.Context(), reader, threadBudget(ids[0], after)); !isUser(err) || !strings.Contains(err.Error(), "not in this thread") {
			t.Fatalf("invalid anchor %s: %v", after, err)
		}
	}
}

func TestOversizedThreadEntryReportsExactRetryBudget(t *testing.T) {
	t.Parallel()
	e, ids := threadFixture(t, 3)
	reader := e.agent("reader")
	for i, after := range ids[:2] {
		opts := threadBudget(ids[0], after)
		opts.MaxBytes = MinInboxBytes
		_, _, err := e.s.ViewPage(t.Context(), reader, opts)

		need := 120 + 150 + 1024
		if i == 0 {
			need += 50
		}
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("needs %d bytes", need)) {
			t.Fatalf("after %d: need %d, got %v", i, need, err)
		}
		opts.MaxBytes = need
		es, more, err := e.s.ViewPage(t.Context(), reader, opts)
		if err != nil || len(es) != 1 || more != (i == 0) {
			t.Fatalf("retry after %d: %d entries, more=%v: %v", i, len(es), more, err)
		}
	}
}

func BenchmarkRepliesToEditedParent(b *testing.B) {
	e, ids := threadFixture(b, 128)
	a, reader := e.agent("alice"), e.agent("reader")
	for i := range 128 {
		e.send(SendInput{Agent: a, Replaces: ids[0], Text: fmt.Sprintf("question %d", i)})
	}
	b.ReportAllocs()
	for b.Loop() {
		es, err := e.s.Thread(b.Context(), reader, ids[0], "")
		if err != nil || len(es) != len(ids) {
			b.Fatalf("got %d: %v", len(es), err)
		}
		for _, entry := range es {
			if entry.ParentLine != "" {
				b.Fatal("quoted an edited question")
			}
		}
	}
}

func TestSiblingPreviewsFollowTheCurrentSnapshot(t *testing.T) {
	t.Parallel()
	e, ids := threadFixture(t, 6)
	reader, a := e.agent("reader"), e.agent("alice")
	check := func(state, line string) {
		t.Helper()
		es, err := e.s.Thread(t.Context(), reader, ids[0], "")
		if err != nil {
			t.Fatal(err)
		}
		replies := 0
		for _, x := range es {
			if x.Parent != ids[0] {
				continue
			}
			replies++
			if x.ParentState != state || x.ParentLine != line {
				t.Fatalf("reply %s: got %q %q, want %q %q", x.ID, x.ParentState, x.ParentLine, state, line)
			}
		}
		if replies != len(ids)-1 {
			t.Fatalf("got %d replies, want %d", replies, len(ids)-1)
		}
	}
	check(ParentHere, "root")
	e.send(SendInput{Agent: a, Replaces: ids[0], Text: "new question"})
	check(ParentHere, "")
	e.send(SendInput{Agent: a, Replaces: ids[0]})
	check(ParentWithdrawn, "")
}

func TestThreadPageRejectsRoomBeforeDisplayingText(t *testing.T) {
	t.Parallel()
	e, ids := threadFixture(t, 1)
	reader := e.agent("reader")
	opts := threadBudget(ids[0], "")
	opts.Room = "missing"
	if es, _, err := e.s.ViewPage(t.Context(), reader, opts); !isUser(err) || !strings.Contains(err.Error(), "room") || len(es) != 0 {
		t.Fatalf("thread with room returned %d entries, error %v", len(es), err)
	}
}

func TestThreadContinuationSkipsAnchorParent(t *testing.T) {
	t.Parallel()
	e, ids := threadFixture(t, 2)
	last := e.send(SendInput{Agent: e.agent("carol"), ReplyTo: ids[1], Text: "last"})
	reader := e.agent("reader")
	kept := 0
	e.s.m.keepHook = func() { kept++ }
	defer func() { e.s.m.keepHook = nil }()
	es, err := e.s.Thread(t.Context(), reader, ids[0], last.ID)
	if err != nil || len(es) != 0 || kept > 2 {
		t.Fatalf("got %d messages, decoded %d records, err=%v", len(es), kept, err)
	}
}

func BenchmarkThreadContinuation(b *testing.B) {
	e, ids := threadFixture(b, 2)
	last := e.send(SendInput{Agent: e.agent("carol"), ReplyTo: ids[1], Text: "last"})
	reader := e.agent("reader")
	b.ReportAllocs()
	for b.Loop() {
		if es, err := e.s.Thread(b.Context(), reader, ids[0], last.ID); err != nil || len(es) != 0 {
			b.Fatal(len(es), err)
		}
	}
}

func TestAThreadOrBranchRefusesABeforeFromElsewhere(t *testing.T) {
	t.Parallel()
	e, ids := threadFixture(t, 3)
	a := e.agent("alice")
	reply := e.send(SendInput{Agent: a, Text: "under", ReplyTo: ids[1]}).ID
	deeper := e.send(SendInput{Agent: a, Text: "deeper", ReplyTo: reply}).ID
	other := e.send(SendInput{Agent: a, Text: "another root"}).ID
	read := func(thread, after, before string) error {
		o := threadBudget(thread, after)
		o.Before = before
		_, _, err := e.s.ViewPage(t.Context(), a, o)
		return err
	}
	// The branch under ids[1] holds reply and deeper, not its sibling ids[2].
	if err := read(ids[1], reply, deeper); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct{ thread, after, before string }{
		"branch, another thread":  {ids[1], reply, other},
		"branch, outside it":      {ids[1], reply, ids[2]},
		"thread, another thread":  {ids[0], ids[1], other},
		"branch, unknown message": {ids[1], reply, strings.Repeat("0", 64)},
	} {
		if err := read(tc.thread, tc.after, tc.before); err == nil || !strings.Contains(err.Error(), "not in this thread") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
