package store

import (
	"database/sql"
	"testing"
	"time"
)

func TestARepeatedCallOfAnAgentWritesItsDateOnceAMinute(t *testing.T) {
	t.Parallel()
	s, path := openTest(t)
	db, err := sql.Open("sqlite", fileURI(path)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	commits := func() (v int64) {
		if err := db.QueryRow(`PRAGMA data_version`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	call := func(name, dir string, at time.Time) Agent {
		t.Helper()
		a, _, err := s.RegisterWith(t.Context(), "self", Agent{ID: name, Label: name, Harness: "h", Cwd: dir}, at, false, LevelAll, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !a.LastSeen.Equal(at) || a.Cwd != dir {
			t.Errorf("%s at %v is answered as %+v", name, at, a)
		}
		return a
	}
	newest := func() string {
		as, err := s.AgentsIn(t.Context(), "h", []string{"/d"})
		if err != nil || len(as) == 0 {
			t.Fatal(as, err)
		}
		return as[0].ID
	}
	call("bob", "/d", t0)
	call("alice", "/d", t0.Add(time.Second))
	for _, c := range []struct {
		what, name, dir string
		after           time.Duration
		writes          bool
	}{
		{"the same again", "alice", "/d", 2 * time.Second, false},
		{"another agent, which is then the latest", "bob", "/d", 3 * time.Second, true},
		{"the first one, the latest again", "alice", "/d", 4 * time.Second, true},
		{"again within the minute", "alice", "/d", ActiveEvery + 3*time.Second, false},
		{"after a minute", "alice", "/d", ActiveEvery + 4*time.Second, true},
		{"from another folder", "alice", "/e", ActiveEvery + 5*time.Second, true},
		{"and back", "alice", "/d", ActiveEvery + 6*time.Second, true},
		{"with the clock set back", "alice", "/d", 0, true},
	} {
		was := commits()
		call(c.name, c.dir, t0.Add(c.after))
		if wrote := commits() != was; wrote != c.writes {
			t.Errorf("%s: written %v, want %v", c.what, wrote, c.writes)
		}
		if c.dir == "/d" && c.after > 0 && newest() != c.name {
			t.Errorf("%s: the latest agent of the folder is %s", c.what, newest())
		}
	}
}
