package store

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

func TestARoomsVersionMovesWithItsOwnMessagesOnly(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	const other = "r_other"
	if err := s.AddRoom(t.Context(), other, "other", "c", t0); err != nil {
		t.Fatal(err)
	}
	if s.views.slot(other) == s.views.slot(testRoom) {
		t.Fatal("the two rooms share a slot: name the other one differently")
	}
	a := testKey("a")
	step := func(name string, here bool, do func() error) {
		t.Helper()
		was, elsewhere := s.RoomVersion(testRoom), s.RoomVersion(other)
		if err := do(); err != nil {
			t.Fatal(name, err)
		}
		if moved := s.RoomVersion(testRoom) != was; moved != here {
			t.Errorf("%s: the version of the room moved: %v", name, moved)
		}
		if here && s.RoomVersion(other) != elsewhere {
			t.Errorf("%s: the version of another room moved", name)
		}
	}
	write := func(r *core.VerifiedRecord) func() error {
		return func() error {
			_, err := s.Write(t.Context(), t0, func(*Reader) (*core.VerifiedRecord, error) { return r, nil })
			return err
		}
	}
	m := mk(t, a, core.RecordFields{Text: "hello"})
	step("a message", true, write(m))
	step("a listing for an agent", false, func() error {
		return s.Show(t.Context(), "bob", testRoom, []Shown{{Key: m.ID(), Version: m.ID(), Msg: m.ID()}})
	})
	step("a read by an agent", false, func() error {
		return s.Seen(t.Context(), "bob", testRoom, func(*Reader) (SeenPlan, error) {
			return SeenPlan{Reads: []Read{{Key: m.ID(), Version: m.ID(), Msg: m.ID()}}}, nil
		})
	})
	edit := mk(t, a, core.RecordFields{Kind: core.KindReplace, Seq: 2, Prev: m.ID(), Ref: m.ID(), Version: 1, Text: "changed"})
	step("an edit", true, write(edit))
	step("a withdrawal", true, write(mk(t, a, core.RecordFields{Kind: core.KindWithdraw, Seq: 3, Prev: edit.ID(), Ref: m.ID()})))
	b := mk(t, testKey("b"), core.RecordFields{Text: "from another machine"})
	step("a record that arrived", true, func() error { _, err := s.PutRecord(t.Context(), b, PutOpts{Now: t0, MayRead: true}); return err })
	sha := core.SHA384Hex([]byte("file"))
	part, err := s.ReservePart(t.Context(), testRoom, m.ID(), sha, 4, t0)
	if err != nil {
		t.Fatal(err)
	}
	step("a piece of a file", true, func() error { return s.PartHave(t.Context(), part, 2) })
	step("a peer's answer about a file", true, func() error {
		return s.NoteFileObs(t.Context(), testRoom, m.ID(), sha, "peer", AnswerHas, t0)
	})
	step("a pull without news", false, func() error {
		_, err := s.Exchange(t.Context(), testRoom, 1, func(*Tx) error { return nil })
		return err
	})
	was := s.RoomVersion(other)
	if err := s.AddRoom(t.Context(), "r_third", "third", "c", t0); err != nil {
		t.Fatal(err)
	}
	if s.RoomVersion(other) == was {
		t.Error("a change that names no room must count for every room")
	}
}

func TestThePollForEndedTextsDoesNotWalkAllRecords(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	if plan := queryPlan(t, s, sqlExpiredCreations); !strings.Contains(plan[0], "SEARCH records USING INDEX records_expiry (created<?)") {
		t.Fatal(plan)
	}
}
