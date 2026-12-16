package node

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Distinct parents outside the selected history force one lookup per preview.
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
	e, reader, replies := historyFixture(t, 50)
	o := historyBudget(len(replies))
	kept := 0
	keepHook = func() { kept++ }
	defer func() { keepHook = nil }()
	got, more, err := e.s.ViewPage(t.Context(), reader, o)
	if err != nil || !more || !slices.Equal(ids(got), replies[47:]) || got[0].ParentLine != "question 47" {
		t.Fatalf("page %v more=%v err=%v", ids(got), more, err)
	}
	if kept > 1+len(replies)+4 {
		t.Fatalf("read %d records for one stream start, %d headers and at most four parents", kept, len(replies))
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

// Compare with the same read without a lower bound. The exact fit still
// includes the continuation hint on a refused oversized first message.
func TestHistoryWindowMatchesFullScan(t *testing.T) {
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
