package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStateSurvivesReopenAndTornLine(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.jsonl")
	s, err := Open(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	q := Question{ID: "q1", Version: "v1", Post: Intent, Nonce: "n1"}
	if err := s.Put(Row{Q: &q}); err != nil {
		t.Fatal(err)
	}
	q.Post, q.TS = Posted, "1.0"
	in := Inbound{Ref: "r1", Question: "q1", State: Queued, At: time.Now()}
	if err := s.Put(Row{Q: &q, In: &in}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	// A crash mid-write leaves a torn last line.
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"q":{"id":"q1","post":"lo`)
	f.Close()
	s, err = Open(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Qs["q1"]; got.Post != Posted || got.TS != "1.0" || got.Nonce != "n1" {
		t.Fatalf("question after reopen: %+v", got)
	}
	if s.In["r1"].State != Queued {
		t.Fatalf("inbound after reopen: %+v", s.In["r1"])
	}
	fi, _ := os.Stat(p)
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("state file mode %o", fi.Mode().Perm())
	}
}

func TestCompactDropsOldFinishedRows(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.jsonl")
	now := time.Now()
	s, _ := Open(p, func() time.Time { return now })
	old := now.Add(-31 * 24 * time.Hour)
	s.Put(Row{In: &Inbound{Ref: "done", State: Done, At: old}})
	s.Put(Row{In: &Inbound{Ref: "queued", State: Queued, At: old}})
	s.Put(Row{Q: &Question{ID: "closed", Closed: "answered", Shown: true, ClosedAt: old}})
	s.Put(Row{Q: &Question{ID: "open"}})
	if err := s.Compact(); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.In["done"]; ok {
		t.Error("old finished inbound kept")
	}
	if _, ok := s.In["queued"]; !ok {
		t.Error("queued inbound dropped")
	}
	if _, ok := s.Qs["closed"]; ok {
		t.Error("old closed question kept")
	}
	s.Close()
	s, _ = Open(p, nil)
	if len(s.Qs) != 1 || len(s.In) != 1 {
		t.Fatalf("after reopen: %d questions, %d inbound", len(s.Qs), len(s.In))
	}
}
