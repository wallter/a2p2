package store

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAHomeBelowVersion18IsRefused: a database made by a build before
// a2p2 0.5.0 (schema version 1 to 17, with the application id wire version
// 3 sets) is refused with ErrOldSchema, whose text says to move the home
// aside, and the file is byte for byte what it was (D89).
// Requirements: I5, AGENTS.md rule 5
func TestAHomeBelowVersion18IsRefused(t *testing.T) {
	for _, v := range []int{1, 12, 17} {
		path := filepath.Join(t.TempDir(), "a2p2.db")
		db, err := sql.Open("sqlite", fileURI(path))
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range []string{
			`CREATE TABLE meta (key TEXT PRIMARY KEY, value INTEGER NOT NULL)`,
			`PRAGMA application_id = 1630695475`,
			`PRAGMA user_version = ` + string(rune('0'+v/10)) + string(rune('0'+v%10)),
		} {
			if _, err := db.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		s, err := Open(path)
		if err == nil {
			s.Close()
			t.Fatalf("version %d: opened", v)
		}
		if !errors.Is(err, ErrOldSchema) || errors.Is(err, ErrOldDatabase) || !strings.Contains(err.Error(), "move the home aside") {
			t.Fatalf("version %d: got %v", v, err)
		}
		if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
			t.Fatalf("version %d: the refused database was changed", v)
		}
		if _, err := os.Stat(path + "-wal"); err == nil {
			t.Fatalf("version %d: a write-ahead log was made", v)
		}
	}
}

// TestAFreshHomeIsAtTheBaselineAndReopens: a new database is made in one
// step at the baseline version, with no step after it, and opening it again
// changes nothing (D89).
func TestAFreshHomeIsAtTheBaselineAndReopens(t *testing.T) {
	if len(migrations) != 0 {
		t.Skip("steps after the baseline exist; TestBaselineEqualsAShippedHome covers version 18")
	}
	path := filepath.Join(t.TempDir(), "a2p2.db")
	for i := 0; i < 2; i++ {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var v, app int
		s.db.QueryRow(`PRAGMA user_version`).Scan(&v)
		s.db.QueryRow(`PRAGMA application_id`).Scan(&app)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if v != baselineVersion || app != appID {
			t.Fatalf("open %d: version %d, application id %d", i, v, app)
		}
	}
}
