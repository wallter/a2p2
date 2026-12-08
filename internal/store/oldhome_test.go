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

// loadV02 makes a database as a2p2 0.2 left it in the one respect that
// matters here: schema version 1 and no application id.
func loadV02(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a2p2.db")
	db, err := sql.Open("sqlite", fileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE meta (key TEXT PRIMARY KEY, value INTEGER NOT NULL)`,
		`CREATE TABLE messages (n INTEGER PRIMARY KEY AUTOINCREMENT, id TEXT NOT NULL)`,
		`PRAGMA user_version = 1`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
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
	if ts := tables(t, s); slices.Contains(ts, "messages") || !slices.Contains(ts, "agents") || !slices.Contains(ts, "meta") {
		t.Fatalf("tables of a new database: %v", ts)
	}
}

// TestALegacyDatabaseWhoseVersionIsOnlyInItsWALIsRefusedUnchanged: a
// daemon of 0.4 or earlier that stopped before checkpointing leaves its
// schema version only in the write-ahead log; the header says version 0.
// Open still refuses it, and neither the database nor its log changes.
func TestALegacyDatabaseWhoseVersionIsOnlyInItsWALIsRefusedUnchanged(t *testing.T) {
	// 0.4 or earlier: a version and no application id. A wire-3 build before
	// 0.5.0: an application id and a version below 18 (ErrOldSchema).
	for _, c := range []struct {
		name    string
		extra   []string
		wantErr error
	}{
		{"0.4", nil, ErrOldDatabase},
		{"before 0.5.0", []string{`PRAGMA application_id = 1630695475`}, ErrOldSchema},
	} {
		t.Run(c.name, func(t *testing.T) { legacyInWAL(t, c.extra, c.wantErr) })
	}
}

func legacyInWAL(t *testing.T, extra []string, wantErr error) {
	t.Helper()
	src := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", fileURI(src))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, q := range append([]string{
		`PRAGMA journal_mode = WAL`,
		`PRAGMA wal_autocheckpoint = 0`,
		`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT)`,
		`CREATE TABLE rooms (id TEXT PRIMARY KEY)`,
		`CREATE TABLE agents (label TEXT PRIMARY KEY)`,
		`PRAGMA user_version = 16`,
	}, extra...) {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// Copy the database and its log while the connection is open, as a
	// crash would leave them: no checkpoint has run.
	dir := t.TempDir()
	path := filepath.Join(dir, "a2p2.db")
	for _, sfx := range []string{"", "-wal"} {
		b, err := os.ReadFile(src + sfx)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path+sfx, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dbBefore, _ := os.ReadFile(path)
	walBefore, _ := os.ReadFile(path + "-wal")
	if len(dbBefore) < 100 || len(walBefore) == 0 {
		t.Fatalf("setup: db %d bytes, wal %d bytes", len(dbBefore), len(walBefore))
	}
	if v := dbBefore[60:64]; !bytes.Equal(v, []byte{0, 0, 0, 0}) {
		t.Fatalf("setup: the header already holds the version %x", v)
	}
	s, err := Open(path)
	if err == nil {
		s.Close()
		t.Fatal("a legacy database with its version only in the WAL was opened")
	}
	if !errors.Is(err, wantErr) {
		t.Fatalf("got %v", err)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(dbBefore, after) {
		t.Fatal("the database was changed")
	}
	if after, err := os.ReadFile(path + "-wal"); err != nil || !bytes.Equal(walBefore, after) {
		t.Fatalf("the WAL was changed (%v)", err)
	}
}
