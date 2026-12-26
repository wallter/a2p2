package store

import (
	"context"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// What a reader keeps in memory about an agent's mail holds until this version
// changes, so each write of the agent's reading state must change it, and no
// write may change it for the other rooms and agents.
func TestEachWriteOfTheReadingStateChangesItsVersion(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	put(t, s, mk(t, testKey("author"), core.RecordFields{Text: "one"}), t0)
	version := func(agent, room string) (n int64) {
		t.Helper()
		if err := s.View(t.Context(), func(rd *Reader) error { n = rd.ReadingVersion(agent, room); return nil }); err != nil {
			t.Fatal(err)
		}
		return n
	}
	read := []Read{{Key: "k", Version: "v", Msg: "m"}}
	ctx := t.Context()
	for _, c := range []struct {
		name  string
		write func() error
	}{
		{"a registration, which starts the streams", func() error { _, err := s.Register(ctx, "self", "bob", t0); return err }},
		{"a receipt", func() error {
			_, err := s.ShowAt(ctx, "bob", testRoom, 0, []Shown{{Key: "k", Version: "v", Msg: "m"}}, nil)
			return err
		}},
		{"a report of a receipt", func() error { return s.Printed(ctx, "bob", "claude:s1", read) }},
		{"a confirmation", func() error {
			return s.Seen(ctx, "bob", testRoom, func(*Reader) (SeenPlan, error) { return SeenPlan{Reads: read}, nil })
		}},
		{"an answer, which confirms what it answers", func() error {
			_, err := s.Write(ctx, t0, func(rd *Reader) (*core.VerifiedRecord, error) {
				rd.SeenWithWrite("bob", SeenPlan{Reads: read})
				return mk(t, testKey("self"), core.RecordFields{Agent: "bob", Text: "answer"}), nil
			})
			return err
		}},
		{"a level", func() error {
			_, err := s.SetLevels(ctx, "bob", []string{testRoom}, LevelNone, func(*Reader, string) ([]string, error) { return nil, nil })
			return err
		}},
		{"leaving", func() error { _, err := s.LeaveRoom(context.Background(), testRoom, t0); return err }},
	} {
		before, other := version("bob", testRoom), version("bob", "another room")
		if err := c.write(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if version("bob", testRoom) == before {
			t.Errorf("%s left the version as it was", c.name)
		}
		if version("bob", "another room") != other {
			t.Errorf("%s changed the version of another room", c.name)
		}
	}
}

func TestReceiptsOfAReadAreNotWrittenForARoomLeftMeanwhile(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := context.Background()
	if _, err := s.LeaveRoom(ctx, testRoom, t0); err != nil {
		t.Fatal(err)
	}
	if err := s.Show(ctx, "alice", testRoom, []Shown{{Key: "k", Version: "v", Msg: "m"}}); err != nil {
		t.Fatalf("show after leave: %v", err)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM shown`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d receipts for a room left, %v", n, err)
	}
}

func TestReceiptsOfAReadAreWrittenForARoomHeld(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := context.Background()
	if err := s.Show(ctx, "alice", testRoom, []Shown{{Key: "k", Version: "v", Msg: "m"}}); err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := s.View(ctx, func(rd *Reader) (err error) { got, err = rd.Receipts("alice", testRoom); return err }); err != nil {
		t.Fatal(err)
	}
	if got["k"] != "v" {
		t.Fatalf("receipts %v", got)
	}
}

func TestReceiptsOfAReadBeforeALeaveAndARejoinAreNotWritten(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := context.Background()
	root := testCreate(t)
	if _, err := s.CreateLogRoom(ctx, logRoom, "team", root, nil, t0); err != nil {
		t.Fatal(err)
	}
	var read int64
	if err := s.View(ctx, func(rd *Reader) (err error) { read, err = rd.RoomGen(logRoom); return err }); err != nil || read == 0 {
		t.Fatalf("generation %d, %v", read, err)
	}
	if _, err := s.LeaveRoom(ctx, logRoom, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	var left int64
	if err := s.View(ctx, func(rd *Reader) (err error) { left, err = rd.RoomGen(logRoom); return err }); err != nil || left != 0 {
		t.Fatalf("generation of a room left %d, %v; want 0", left, err)
	}
	now, err := s.CreateLogRoom(ctx, logRoom, "team", root, nil, t0.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if now == read {
		t.Fatalf("rejoin kept generation %d", now)
	}
	if _, err := s.ShowAt(ctx, "alice", logRoom, read, []Shown{{Key: "k", Version: "v", Msg: "m"}}, nil); err != nil {
		t.Fatalf("show of an earlier generation: %v", err)
	}
	var got map[string]string
	if err := s.View(ctx, func(rd *Reader) (err error) { got, err = rd.Receipts("alice", logRoom); return err }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("receipts %v written into the rejoined room from a read before the leave", got)
	}

	if _, err := s.ShowAt(ctx, "alice", logRoom, now, []Shown{{Key: "k", Version: "v", Msg: "m"}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.View(ctx, func(rd *Reader) (err error) { got, err = rd.Receipts("alice", logRoom); return err }); err != nil {
		t.Fatal(err)
	}
	if got["k"] != "v" {
		t.Fatalf("receipts %v of the current generation", got)
	}
}
