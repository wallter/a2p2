package store

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

func TestAPrintBelongsToTheSessionsThatMadeIt(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	put(t, s, mk(t, testKey("author"), core.RecordFields{Text: "one"}), t0)
	long := "claude:" + strings.Repeat("x", maxPrintedBy-20)
	for _, c := range []struct {
		name    string
		printed []string
		is, not []string
	}{
		{"one", []string{"claude:1"}, []string{"claude:1", ""}, []string{"claude:2", "claude:", "1"}},
		{"two", []string{"claude:1", "codex:2", "claude:1"}, []string{"claude:1", "codex:2"}, []string{"codex:3"}},
		{"unknown first", []string{"", "claude:1"}, []string{"claude:1", "claude:2"}, nil},
		{"unknown later", []string{"claude:1", ""}, []string{"claude:2"}, nil},
		{"too many", []string{"claude:1", long, "codex:2"}, []string{"codex:2"}, []string{"claude:1"}},
		{"not an ID", []string{"a b"}, []string{"claude:1"}, nil},
	} {
		read := []Read{{Key: c.name, Version: "v"}}
		if _, err := s.ShowAt(t.Context(), "bob", testRoom, 0, []Shown{{Key: c.name, Version: "v", Msg: "m"}}, nil); err != nil {
			t.Fatal(err)
		}
		for _, session := range c.printed {
			if err := s.Printed(t.Context(), "bob", session, read); err != nil {
				t.Fatal(err)
			}
		}
		var r Receipt
		if err := s.View(t.Context(), func(rd *Reader) error {
			all, err := rd.HowShown("bob", testRoom)
			r = all[c.name]
			return err
		}); err != nil {
			t.Fatal(err)
		}
		for _, session := range c.is {
			if !r.PrintedFor(session) {
				t.Errorf("%s: %+v is not a print of %q", c.name, r, session)
			}
		}
		for _, session := range c.not {
			if r.PrintedFor(session) {
				t.Errorf("%s: %+v is a print of %q", c.name, r, session)
			}
		}
	}
}
