package store

import (
	"context"
	"testing"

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
		{"a report of a receipt", func() error { return s.ChangeShown(ctx, "bob", read, ShownListed, ShownPrinted) }},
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
