package store

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

func TestMarksSayWhatARowForEachStreamWouldSay(t *testing.T) {
	t.Parallel()
	for seed := range seeds(t, "A2P2_POSITION_SEEDS", 12) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			p := newPositionsRun(t, int64(seed))
			p.admit()
			p.run(80)
			p.settle()
		})
	}
}

func TestTheStepTo29KeepsEveryPositionOfAVersion28Home(t *testing.T) {
	t.Parallel()
	kinds := map[string]int{}
	for seed := range seeds(t, "A2P2_POSITION_SEEDS", 12) {
		p := newPositionsRun(t, int64(1000+seed))
		p.admit()
		p.run(70)
		for _, room := range positionRooms {
			for _, st := range p.streams(room) {
				for _, a := range p.agents {
					c, ok := p.plain[[4]string{a, room, st.Author, st.Epoch}]
					switch {
					case !ok:
						kinds["no position"]++
					case c.Early != c.Start:
						kinds["a brief"]++
					case c.Pos == c.Start:
						kinds["never moved"]++
					case c.Pos < st.Contig:
						kinds["moved"]++
					default:
						kinds["read to the end"]++
					}
				}
			}
		}
		p.to28()
		p.open()
		p.check()
		p.run(30) // and goes on as if it had always been so
	}
	if len(kinds) != 5 {
		t.Fatalf("not every state of a position was met: %v", kinds)
	}
}

// A copy put back holds older records and older marks. What comes again is new.
func TestARestoredOlderCopyKeepsThePositionsItHad(t *testing.T) {
	t.Parallel()
	for seed := range 6 {
		p := newPositionsRun(t, int64(2000+seed))
		p.admit()
		p.run(40)
		file := filepath.Join(t.TempDir(), "copy.db")
		if err := Snapshot(t.Context(), p.path, file); err != nil {
			t.Fatal(err)
		}
		plain, heads, agents := maps.Clone(p.plain), maps.Clone(p.heads), slices.Clone(p.agents)
		p.run(30)
		if err := p.s.Close(); err != nil {
			t.Fatal(err)
		}
		p.path, p.plain, p.heads, p.agents = file, plain, heads, agents
		p.note("restored")
		p.open()
		p.check()
		p.run(30)
	}
}

func TestARoomIsSilentOnlyWithoutGapsHiddenAuthorsAndUnreadRecords(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := t.Context()
	silentAt := int64(-1)
	check := func(agent, want string) {
		t.Helper()
		var got map[string]string
		if err := s.View(ctx, func(rd *Reader) (err error) {
			got, err = rd.SilentRooms(agent, selfNode, []string{testRoom}, func(string) int64 { return silentAt })
			return err
		}); err != nil || got[testRoom] != want {
			t.Fatalf("%s: level %q, want %q: %v", agent, got[testRoom], want, err)
		}
	}
	level := func(room, level string) {
		t.Helper()
		if _, err := s.SetLevels(ctx, "alice", []string{room}, level, func(*Reader, string) ([]string, error) { return nil, nil }); err != nil {
			t.Fatal(err)
		}
	}
	member := func(admitted bool) {
		t.Helper()
		if err := s.ReplaceMembers(ctx, testRoom, []RoomMember{{Node: nodeOf(testKey("remote")), Member: admitted, Admitted: admitted}}, t0); err != nil {
			t.Fatal(err)
		}
	}
	known := func(n int64) {
		t.Helper()
		if err := s.NoteKnown(ctx, testRoom, nodeOf(testKey("remote")), headEpoch(1), n, t0); err != nil {
			t.Fatal(err)
		}
	}
	read := func(agent, author string, n int64) {
		t.Helper()
		if err := s.Seen(ctx, agent, testRoom, func(*Reader) (SeenPlan, error) {
			return SeenPlan{Cursors: []Cursor{{Author: nodeOf(testKey(author)), Epoch: headEpoch(1), Pos: n}}}, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.View(ctx, func(rd *Reader) error { _, err := rd.SilentRooms("alice", "self", nil, nil); return err }); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unregistered reader: %v", err)
	}
	for _, a := range []string{"alice", "bob"} {
		if _, err := s.Register(ctx, selfNode, a, t0); err != nil {
			t.Fatal(err)
		}
	}
	check("alice", LevelAll)
	level(testRoom, LevelAddressed)
	check("alice", LevelAddressed)
	check("bob", LevelAll)
	one := mk(t, testKey("self"), core.RecordFields{Epoch: headEpoch(1)})
	put(t, s, one, t0)
	check("alice", "")
	read("bob", "self", 1)
	check("alice", "")
	check("bob", LevelAll)
	read("alice", "self", 1)
	check("alice", LevelAddressed)
	member(true)
	put(t, s, mk(t, testKey("remote"), core.RecordFields{Epoch: headEpoch(1)}), t0)
	check("alice", "")
	silentAt = 2 // both streams end where a walk found nothing
	check("alice", LevelAddressed)
	silentAt = -1
	read("alice", "remote", 1)
	check("alice", LevelAddressed)
	known(2)
	check("alice", "")
	silentAt = 2
	check("alice", "")
	member(false)
	check("alice", "")
}
