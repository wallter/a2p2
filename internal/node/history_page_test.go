package node

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func historyFixture(t testing.TB, n int) (*surfEnv, string, []string) {
	e := newSurf(t)
	writer, reader := e.agent("writer"), e.agent("reader")
	parents := make([]string, n)
	for i := range parents {
		parents[i] = e.send(SendInput{Agent: writer, Text: fmt.Sprintf("question %d", i)}).ID
	}
	replies := make([]string, n)
	for i := range replies {
		replies[i] = e.send(SendInput{Agent: writer, Text: strings.Repeat("x", 1024), ReplyTo: parents[i]}).ID
	}
	return e, reader, replies
}

func historyBudget(n int) ViewOpts {
	o := threadBudget("", "")
	o.Limit = n
	o.Fit = func(es []Entry, budget int) (int, int) {
		return FitPage(len(es), budget, func(n int) int { return threadSize(es[len(es)-n:], n < len(es)) })
	}
	return o
}

func TestHistoryBudgetBoundsParentReads(t *testing.T) {
	t.Parallel()
	e, reader, replies := historyFixture(t, 50)
	o := historyBudget(len(replies))
	kept := 0
	e.s.m.keepHook = func() { kept++ }
	defer func() { e.s.m.keepHook = nil }()
	got, more, err := e.s.ViewPage(t.Context(), reader, o)
	if err != nil || !more || !slices.Equal(ids(got), replies[47:]) || got[0].ParentLine != "question 47" {
		t.Fatalf("page %v more=%v err=%v", ids(got), more, err)
	}
	if kept > len(replies)+4 {
		t.Fatalf("read %d records for %d headers and at most four parents", kept, len(replies))
	}
}

func BenchmarkHistoryViewBudget(b *testing.B) {
	e, reader, replies := historyFixture(b, 50)
	for _, budget := range []int{4096, MaxInboxBytes} {
		b.Run(fmt.Sprint(budget), func(b *testing.B) {
			o := historyBudget(len(replies))
			o.MaxBytes = budget
			b.ReportAllocs()
			for b.Loop() {
				es, more, err := e.s.ViewPage(b.Context(), reader, o)
				if err != nil || !more || len(es) == 0 {
					b.Fatal(len(es), more, err)
				}
			}
		})
	}
}

func TestHistoryWindowMatchesFullScan(t *testing.T) {
	t.Parallel()
	e, reader, replies := historyFixture(t, 12)
	writer := e.agent("writer")
	e.send(SendInput{Agent: writer, Replaces: replies[10], Text: "short update"})
	e.send(SendInput{Agent: writer, Replaces: replies[9]})
	for _, before := range []string{"", replies[11], replies[8]} {
		for _, limit := range []int{1, 2, 12} {
			for _, budget := range []int{512, 1294, 1344, 4096, MaxInboxBytes} {
				o := historyBudget(limit)
				o.Before, o.MaxBytes = before, budget
				got, more, err := e.s.ViewPage(t.Context(), reader, o)
				o.MinEntryBytes = nil
				want, partial, fullErr := e.s.ViewPage(t.Context(), reader, o)
				if !reflect.DeepEqual(got, want) || more != partial || fmt.Sprint(err) != fmt.Sprint(fullErr) {
					t.Fatalf("before %q limit %d budget %d: %v more=%v err=%v, full scan %v more=%v err=%v", before, limit, budget, ids(got), more, err, ids(want), partial, fullErr)
				}
			}
		}
	}
}

func TestHistoryWindowKeepsOmittedMachineKeys(t *testing.T) {
	t.Parallel()
	other, local, s, room, agent := sharedRoom(t, "team")
	other.register("bot")
	other.send(room, "bot", "older")
	deliver(local, other, room)
	for range 2 {
		local.tick()
		if _, err := s.Send(t.Context(), SendInput{Agent: agent, Room: room, Text: strings.Repeat("x", 1024)}); err != nil {
			t.Fatal(err)
		}
	}
	o := historyBudget(3)
	o.MaxBytes = 512
	nodes := map[string]bool{}
	es, err := s.roomHistory(t.Context(), "claude-x", room, 3, histRead{window: o.window()}, nodes)
	if err != nil || len(es) != 2 || !nodes[other.id] || !nodes[local.id] {
		t.Fatalf("kept %d candidates, keys %v: %v", len(es), nodes, err)
	}
	for _, entry := range es {
		if entry.FromNode != local.id {
			t.Fatal("expected older remote entry outside the window")
		}
	}
}

func TestHistoryRetryOmitsHintAfterWithdrawal(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	reader, writer := e.agent("reader"), e.agent("writer")
	old := e.send(SendInput{Agent: writer, Text: "older"})
	e.send(SendInput{Agent: writer, Replaces: old.ID})
	latest := e.send(SendInput{Agent: writer, Text: strings.Repeat("x", 1024)})
	o := historyBudget(10)
	o.MaxBytes = 512
	_, _, err := e.s.ViewPage(t.Context(), reader, o)
	need := 120 + 150 + 1024
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("needs %d bytes", need)) {
		t.Fatalf("retry without continuation: %v", err)
	}
	o.MaxBytes = need
	got, more, err := e.s.ViewPage(t.Context(), reader, o)
	if err != nil || more || len(got) != 1 || got[0].ID != latest.ID {
		t.Fatalf("retry %v more=%v err=%v", ids(got), more, err)
	}
}

func TestHistoryPagesInTheOrderWrittenAndABoundaryWithdrawnSinceStillWorks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	e := newSurf(t)
	at := time.Now().Truncate(time.Millisecond)
	e.now = func() time.Time { return at }
	e.restart()
	alice := e.agent("alice")
	var ids []string
	for i := 0; i < 5; i++ {
		ids = append(ids, e.send(SendInput{Agent: alice, Text: "m" + string(rune('0'+i))}).ID)
	}
	page := func(before string, n int) []string {
		t.Helper()
		es, err := e.s.History(ctx, "", "", before, n)
		if err != nil {
			t.Fatalf("history before %q: %v", before, err)
		}
		var out []string
		for _, x := range es {
			out = append(out, x.ID)
		}
		return out
	}
	if got := page("", 2); strings.Join(got, ",") != strings.Join(ids[3:], ",") {
		t.Fatalf("newest page %v, want %v", got, ids[3:])
	}

	e.send(SendInput{Agent: alice, Replaces: ids[3]})
	if got := page(ids[3], 2); strings.Join(got, ",") != strings.Join(ids[1:3], ",") {
		t.Fatalf("page before a withdrawn boundary %v, want %v", got, ids[1:3])
	}
	if got := page("", 10); strings.Join(got, ",") != strings.Join([]string{ids[0], ids[1], ids[2], ids[4]}, ",") {
		t.Fatalf("all %v", got)
	}
	if got := page(ids[1], 10); strings.Join(got, ",") != ids[0] {
		t.Fatalf("first page %v", got)
	}
	if _, err := e.s.History(ctx, "", "", strings.Repeat("a", 32), 2); !isUser(err) {
		t.Fatalf("unknown boundary: %v", err)
	}
}
