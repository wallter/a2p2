package store

import (
	"fmt"
	"path/filepath"
	"testing"
)

func BenchmarkReadingPage(b *testing.B) {
	s, err := Open(filepath.Join(b.TempDir(), "test.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	ctx := b.Context()
	if err := s.AddRoom(ctx, testRoom, "team", "", t0); err != nil {
		b.Fatal(err)
	}
	for _, n := range []int{1, 100, 512} {
		rows := make([]Shown, n)
		reads := make([]Read, n)
		for i := range rows {
			id := fmt.Sprintf("%096x", i)
			rows[i] = Shown{Key: id, Version: id, Msg: id}
			reads[i] = Read(rows[i])
		}
		show := func(b *testing.B) {
			if err := s.Show(ctx, "reader", testRoom, rows); err != nil {
				b.Fatal(err)
			}
		}
		show(b)
		b.Run(fmt.Sprintf("repeat/%d", n), func(b *testing.B) {
			for b.Loop() {
				show(b)
			}
		})
		b.Run(fmt.Sprintf("show-and-confirm/%d", n), func(b *testing.B) {
			// Exercise changed versions on every pass, including when
			// the prior confirmations already exist.
			versions := [2]string{fmt.Sprintf("%096x", n), fmt.Sprintf("%096x", n+1)}
			for b.Loop() {
				versions[0], versions[1] = versions[1], versions[0]
				for i := range rows {
					rows[i].Version, reads[i].Version = versions[0], versions[0]
				}
				show(b)
				if err := s.Seen(ctx, "reader", testRoom, func(*Reader) (SeenPlan, error) { return SeenPlan{Reads: reads}, nil }); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestReadingPagePreservesReceiptsAcrossBatches(t *testing.T) {
	s, _ := openTest(t)
	ctx := t.Context()
	rows := make([]Shown, 2*readingBatch+1)
	for i := range rows {
		k := fmt.Sprintf("key-%04d", i)
		rows[i] = Shown{Key: k, Version: "initial", Msg: k}
	}
	show := func(page []Shown, want bool) {
		t.Helper()
		before := s.InboxChanges()
		changed, err := s.ShowAt(ctx, "reader", testRoom, 0, page)
		if err != nil || changed != want || (s.InboxChanges() != before) != want {
			t.Fatalf("changed=%t want=%t err=%v", changed, want, err)
		}
	}
	show(rows, true)
	show(rows, false)
	before := s.InboxChanges()
	if err := s.Seen(ctx, "reader", testRoom, func(*Reader) (SeenPlan, error) { return SeenPlan{}, nil }); err != nil || before != s.InboxChanges() {
		t.Fatalf("empty confirmation changed inbox: %v", err)
	}
	mark := Shown{Key: TextMarkKey(rows[0].Msg), Version: "thread", Msg: rows[0].Msg}
	show([]Shown{rows[0], mark, rows[1]}, false)
	rows[len(rows)-1].Version = "edited"
	show(rows, true)
	show(rows, false)
	// Repeated keys keep their last version, including across statements.
	revised := rows[0]
	revised.Version = "edited"
	show([]Shown{revised, rows[0], revised}, true)
	rows[0] = revised
	if err := s.Show(ctx, "other", testRoom, rows); err != nil {
		t.Fatal(err)
	}
	plan := func(rd *Reader) (SeenPlan, error) {
		listed, err := rd.Receipts("reader", testRoom)
		if err != nil {
			return SeenPlan{}, err
		}
		var p SeenPlan
		for _, r := range rows {
			if listed[r.Key] != r.Version {
				return SeenPlan{}, fmt.Errorf("receipt %q: got %q, want %q", r.Key, listed[r.Key], r.Version)
			}
			p.Reads = append(p.Reads, Read(r))
		}
		p.Reads = append(p.Reads, Read{Key: rows[0].Key, Version: "final", Msg: rows[0].Msg})
		return p, nil
	}
	// Fail after the first batch. Neither the reads nor the receipt
	// deletions from that batch may survive the transaction.
	trigger := fmt.Sprintf(`CREATE TRIGGER fail_read BEFORE INSERT ON reads
		WHEN NEW.key = 'key-%04d' BEGIN SELECT RAISE(ABORT,'stop'); END`, len(rows)-1)
	if _, err := s.db.Exec(trigger); err != nil {
		t.Fatal(err)
	}
	if err := s.Seen(ctx, "reader", testRoom, plan); err == nil {
		t.Fatal("expected later batch to fail")
	}
	if _, err := s.db.Exec("DROP TRIGGER fail_read"); err != nil {
		t.Fatal(err)
	}
	if len(snapshot(t, s, "reader").Reads) != 0 {
		t.Fatal("partial reads after failed confirmation")
	}
	if err := s.Seen(ctx, "reader", testRoom, plan); err != nil {
		t.Fatal(err)
	}
	if err := s.View(ctx, func(rd *Reader) error {
		for agent, want := range map[string]int{"reader": 0, "other": len(rows)} {
			got, err := rd.Receipts(agent, testRoom)
			if err != nil || len(got) != want {
				t.Fatalf("%s: got %d receipts want %d: %v", agent, len(got), want, err)
			}
		}
		reads, err := rd.Reads("reader", testRoom)
		if err != nil || len(reads) != len(rows) || reads[0].Version != "final" || reads[len(reads)-1].Version != "edited" {
			t.Fatalf("got %d reads: %v", len(reads), err)
		}
		ok, err := rd.ShownVersion("reader", testRoom, mark.Msg, mark.Version)
		if err != nil || !ok {
			t.Fatalf("lost thread mark: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
