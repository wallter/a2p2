package store

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// loadV02 writes the schema-version-1 fixture, a database as v0.2 left
// it, to a fresh file and returns its path.
func loadV02(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "v02-schema1.sql"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "a2p2.db")
	db, err := sql.Open("sqlite", fileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(string(b)); err != nil {
		t.Fatal(err)
	}
	return path
}

// tables lists the tables of s.
func tables(t *testing.T, s *Store) []string {
	t.Helper()
	rows, err := s.db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	return out
}

// TestADatabaseFromBeforeVersion3IsRefusedAndLeftAsItWas replaces the test
// of migration 10: databases of a2p2 0.2 (a real schema-version-1 file)
// and of 0.4 (the current schema without the version 3 application id)
// are refused with ErrOldDatabase, byte for byte unchanged. A new
// database is made, with no v0.2 data pending.
func TestADatabaseFromBeforeVersion3IsRefusedAndLeftAsItWas(t *testing.T) {
	v04 := func(t *testing.T) string {
		path := filepath.Join(t.TempDir(), "a2p2.db")
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`PRAGMA application_id = 0`); err != nil {
			t.Fatal(err)
		}
		s.Close()
		return path
	}
	for name, mk := range map[string]func(*testing.T) string{"0.2": loadV02, "0.4": v04} {
		t.Run(name, func(t *testing.T) {
			path := mk(t)
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			s, err := Open(path)
			if err == nil {
				s.Close()
				t.Fatal("an old database was opened")
			}
			if !errors.Is(err, ErrOldDatabase) || !strings.Contains(err.Error(), "move the home aside") {
				t.Fatalf("got %v", err)
			}
			if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
				t.Fatal("the old database was changed")
			}
		})
	}
	s, err := Open(filepath.Join(t.TempDir(), "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var removed int
	if err := s.db.QueryRow(`SELECT count(*) FROM meta WHERE key = 'v02_removed'`).Scan(&removed); err != nil || removed != 0 {
		t.Fatalf("migration 10 marked v0.2 rows removed on a new database: %d %v", removed, err)
	}
	if ts := tables(t, s); slices.Contains(ts, "messages") || !slices.Contains(ts, "agents") || !slices.Contains(ts, "meta") {
		t.Fatalf("tables of a new database: %v", ts)
	}
}
