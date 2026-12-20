package node

import (
	"fmt"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func seedOtherStreams(t testing.TB, e *surfEnv, count int) {
	t.Helper()
	now := time.Now().Add(-time.Minute)
	for n := 1; n <= count; n++ {
		r, err := core.NewRecord(e.key, core.RecordFields{
			Room: e.s.LocalRoom(), Epoch: fmt.Sprintf("%016x", n), Seq: 1,
			Kind: core.KindMessage, Agent: "alice", Created: now, Text: "another stream",
		})
		if err != nil {
			t.Fatal(err)
		}
		vr, err := r.Verified(testKeys)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := e.st.PutRecord(t.Context(), vr, store.PutOpts{Now: now, MayRead: true}); err != nil || out != store.OutcomeStored {
			t.Fatalf("put %s %v", out, err)
		}
	}
}

func TestIndexedViewsSkipUnrelatedStreams(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	reader := e.agent("reader")
	e.level(reader, "", store.LevelAll)
	msg := e.send(SendInput{Agent: e.agent("alice"), Text: "target"})
	seedOtherStreams(t, e, 8)
	ctx := t.Context()
	gen, held, err := e.st.RoomGen(ctx, e.s.LocalRoom())
	if err != nil || !held || gen == 0 {
		t.Fatal(gen, held, err)
	}
	kept := 0
	e.s.m.keepHook = func() { kept++ }
	defer func() { e.s.m.keepHook = nil }()
	check := func(name string, max int, entries []Entry, err error) {
		t.Helper()
		if err != nil || len(entries) != 1 || entries[0].ID != msg.ID || entries[0].gen != gen || kept > max {
			t.Errorf("%s decoded %d records, want at most %d and one entry from generation %d: %v %v", name, kept, max, gen, entries, err)
		}
		kept = 0
	}
	es, err := e.s.History(ctx, reader, "", "", 1)
	check("history", 1, es, err)
	es, err = e.s.Search(ctx, reader, "", "target", "", 1)
	check("search", 1, es, err)
	es, err = e.s.Thread(ctx, reader, msg.ID, "")
	check("thread", 2, es, err)
	if got := e.s.earlierIn(ctx, e.s.LocalRoom(), time.Now().Add(time.Minute)); got != 9 || kept != 0 {
		t.Errorf("earlier count %d decoded %d records, want nine messages and no decodes", got, kept)
	}
	kept = 0
	if _, err := e.s.m.Level(ctx, e.s.LocalRoom(), "unregistered"); err != ErrUnknownAgent {
		t.Errorf("level of unknown reader: %v", err)
	}
	if _, err := e.s.Levels(ctx, reader, "unknown", ""); err == nil {
		t.Fatal("unknown room returned a subscription")
	}
	levels, err := e.s.Levels(ctx, reader, "", "")
	if err != nil || len(levels) != 1 || levels[0].Level != store.LevelAll || kept != 0 {
		t.Errorf("levels decoded %d records, want none: %+v %v", kept, levels, err)
	}
	es, err = e.s.Skipped(ctx, reader, "", msg.ID, 1)
	if err != nil || len(es) != 0 || kept > 1 {
		t.Errorf("empty skipped page with anchor decoded %d records: %v %v", kept, es, err)
	}
}

func TestIndexedHistoryExcludesHiddenAuthors(t *testing.T) {
	t.Parallel()
	a, room, _ := shrinkAdmitted(t)
	ctx := t.Context()
	s, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if es, err := s.History(ctx, "", room, "", 10); err != nil || len(es) != 0 {
		t.Fatalf("history after admission changed: %v %v", ids(es), err)
	}
	if n := s.earlierIn(ctx, room, time.Now().Add(time.Hour)); n != 0 {
		t.Fatalf("earlier count included %d hidden messages", n)
	}
}

func BenchmarkIndexedViewsManyStreams(b *testing.B) {
	e := newSurf(b)
	reader := e.agent("reader")
	msg := e.send(SendInput{Agent: e.agent("alice"), Text: "target"})
	seedOtherStreams(b, e, 128)
	for _, view := range []string{"history", "search", "thread", "levels"} {
		b.Run(view, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				var err error
				var entries []Entry
				switch view {
				case "history":
					entries, err = e.s.History(b.Context(), reader, "", "", 1)
				case "search":
					entries, err = e.s.Search(b.Context(), reader, "", "target", "", 1)
				case "thread":
					entries, err = e.s.Thread(b.Context(), reader, msg.ID, "")
				case "levels":
					_, err = e.s.Levels(b.Context(), reader, "", "")
				}
				if err != nil || (view != "levels" && len(entries) != 1) {
					b.Fatal(len(entries), err)
				}
			}
		})
	}
}
