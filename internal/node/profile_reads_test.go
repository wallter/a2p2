package node

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Keep the visible work fixed as short-lived workers accumulate.
func BenchmarkProfileReads(b *testing.B) {
	for _, n := range []int{1, 512} {
		b.Run(fmt.Sprintf("profiles=%d", n), func(b *testing.B) {
			ctx := b.Context()
			e := newSurf(b)
			now := time.Now()
			e.now = func() time.Time { return now }
			e.restart()
			room, err := e.s.CreateRoom(ctx, "team")
			if err != nil {
				b.Fatal(err)
			}
			reader := e.agent("reader")
			for i := 1; i < n; i++ {
				e.agent(fmt.Sprintf("worker%d", i))
			}
			now = now.Add(NewLabelWindow + time.Minute)
			defer e.s.board.openWait("reader", waitScope{})()
			b.Run("empty", func(b *testing.B) {
				for b.Loop() {
					v, err := e.s.Inbox(ctx, reader, e.s.local, InboxOpts{})
					if err != nil || len(v.Entries) != 0 || v.Earlier != 0 {
						b.Fatalf("inbox: %+v %v", v, err)
					}
				}
			})
			b.Run("recipient", func(b *testing.B) {
				for b.Loop() {
					to, err := e.s.addressees(ctx, room.ID, []string{"reader"})
					if err != nil || len(to) != 1 || to[0].Agent != "reader" {
						b.Fatalf("to: %+v %v", to, err)
					}
				}
			})
			b.Run("listener", func(b *testing.B) {
				for b.Loop() {
					v := e.s.AgentStatuses(false)
					if len(v) != 1 || v[0].Harness != "test" {
						b.Fatalf("board: %+v", v)
					}
				}
			})
		})
	}
}

// Requirements: A1
func TestProfileLookupsPreserveAmbiguityAndFullIDs(t *testing.T) {
	ctx := t.Context()
	other, victim, s, room, _ := twinRoom(t)
	other.register("reviewer")
	other.send(room, "reviewer", "before")
	deliver(victim, other, room)
	victim.tick()
	to, err := s.addressees(ctx, room, []string{"reviewer"})
	if err != nil || len(to) != 1 || to[0].Node != other.id {
		t.Fatalf("remote writer: %+v %v", to, err)
	}
	if _, err := s.Register(ctx, "test", "reviewer", ""); err != nil {
		t.Fatal(err)
	}
	_, err = s.addressees(ctx, room, []string{"reviewer"})
	if err == nil || !strings.Contains(err.Error(), "reviewer@"+other.id) || !strings.Contains(err.Error(), "reviewer@"+victim.id) {
		t.Fatalf("ambiguous label: %v", err)
	}
	v, err := s.Inbox(ctx, "reviewer@"+victim.id, room, InboxOpts{})
	if err != nil || v.Earlier != 1 || len(v.Entries) != 0 {
		t.Fatalf("full ID inbox: %+v %v", v, err)
	}
}

// Requirements: A1
func TestListenerHarnessesIncludeOnlyOpenWaitsAndReports(t *testing.T) {
	e := newSurf(t)
	for _, label := range []string{"anna", "bea", "cam", "dan"} {
		if _, err := e.s.Register(t.Context(), "via-"+label, label, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.s.ReportAgentStatus(t.Context(), StatusReport{Agent: "bea", State: StateWorking}); err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"cam", "bea", "anna", "anna"} {
		defer e.s.board.openWait(label, waitScope{})()
	}
	got := e.s.AgentStatuses(false)
	if len(got) != 3 {
		t.Fatalf("board: %+v", got)
	}
	for i, label := range []string{"anna", "bea", "cam"} {
		v := got[i]
		if v.Agent != label || v.Harness != "via-"+label || !v.Listening || (v.State == StateWorking) != (label == "bea") {
			t.Fatalf("board: %+v", got)
		}
	}
}
