package store

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAHomeBelowVersion24IsRefused(t *testing.T) {
	t.Parallel()
	for _, v := range []int{1, 12, 17, 20, 23} {
		path := filepath.Join(t.TempDir(), "a2p2.db")
		db, err := sql.Open("sqlite", fileURI(path))
		if err != nil {
			t.Fatal(err)
		}
		if v == 20 {
			if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
				t.Fatal(err)
			}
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
		if _, err := os.Stat(path + "-wal"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("version %d: a write-ahead log was made", v)
		}
	}
}

func TestAFreshHomeIsAtTheBaselineAndReopens(t *testing.T) {
	t.Parallel()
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
		if v != oldestVersion+len(migrations) || app != appID {
			t.Fatalf("open %d: version %d, application id %d", i, v, app)
		}
	}
}

func TestOpenEnablesFullSyncAndOpenTestDisablesIt(t *testing.T) {
	t.Parallel()
	p1 := filepath.Join(t.TempDir(), "durable.db")
	s1, err := Open(p1)
	if err != nil {
		t.Fatal(err)
	}
	defer s1.Close()
	var sync1 int
	if err := s1.db.QueryRow(`PRAGMA synchronous`).Scan(&sync1); err != nil || sync1 != 2 {
		t.Fatalf("Open PRAGMA synchronous = %d (%v), want 2 (FULL)", sync1, err)
	}
	p2 := filepath.Join(t.TempDir(), "fast.db")
	s2, err := OpenTest(p2)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	var sync2 int
	if err := s2.db.QueryRow(`PRAGMA synchronous`).Scan(&sync2); err != nil || sync2 != 0 {
		t.Fatalf("OpenTest PRAGMA synchronous = %d (%v), want 0 (OFF)", sync2, err)
	}
}

func TestSchemaCheckReadsMigrationPastOldHeader(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "a2p2.db")
	db, err := sql.Open("sqlite", fileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, q := range []string{
		"PRAGMA journal_mode=WAL", "PRAGMA wal_autocheckpoint=0",
		"PRAGMA application_id=1630695475", "PRAGMA user_version=20",
		"PRAGMA wal_checkpoint(TRUNCATE)", "PRAGMA user_version=24",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	head, err := os.ReadFile(path)
	if err != nil || len(head) < 100 || !bytes.Equal(head[60:64], []byte{0, 0, 0, 20}) {
		t.Fatalf("expected old schema in checkpoint: %v", err)
	}
	if r, err := InspectSchema(path); err != nil || r.Version != 24 || r.Status != "migration_required" {
		t.Fatalf("uncheckpointed migration: %+v %v", r, err)
	}
	if err := checkSchemaRange(path); err != nil {
		t.Fatal(err)
	}
}

func TestInspectSchemaNeverMigratesOrCreatesALog(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		v      int
		status string
	}{{oldestVersion - 1, "too_old"}, {oldestVersion, "migration_required"}, {latestVersion(), "current"}, {latestVersion() + 1, "too_new"}} {
		if tc.status == "migration_required" && oldestVersion == latestVersion() {
			continue
		}
		path := filepath.Join(t.TempDir(), "a2p2.db")
		db, err := sql.Open("sqlite", fileURI(path))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(fmt.Sprintf("PRAGMA journal_mode=WAL; PRAGMA application_id=%d; PRAGMA user_version=%d", appID, tc.v)); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		r, err := InspectSchema(path)
		if err != nil || r.Version != tc.v || r.Status != tc.status {
			t.Fatalf("schema %d: %+v %v", tc.v, r, err)
		}
		if tc.status == "too_new" {
			if db, err := Open(path); err == nil {
				db.Close()
				t.Fatal("opened newer database")
			} else if !errors.Is(err, ErrNewSchema) {
				t.Fatal(err)
			}
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("database changed: %v", err)
		}
		if files, err := os.ReadDir(filepath.Dir(path)); err != nil || len(files) != 1 {
			t.Fatalf("side files: %v %v", files, err)
		}
	}
}

func TestInspectSchemaRefusesUnknownDatabase(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "a2p2.db")
	db, err := sql.Open("sqlite", fileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, v := range []int{-1, 0, latestVersion()} {
		if _, err := db.Exec(fmt.Sprintf("PRAGMA application_id=99; PRAGMA user_version=%d", v)); err != nil {
			t.Fatal(err)
		}
		if v < 0 {
			if err := checkSchemaRange(path); err == nil || !strings.Contains(err.Error(), "invalid schema version") {
				t.Fatalf("negative schema: %v", err)
			}
		}
		if _, err := InspectSchema(path); err == nil || (v > 0 && !errors.Is(err, ErrOldDatabase)) {
			t.Fatalf("version %d: %v", v, err)
		}
	}
}

func TestInspectAndOpenRefuseDatabaseSymlink(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "a2p2.db")
	target := filepath.Join(dir, "other.db")
	db, err := Open(target)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skip(err)
	}
	if _, err := InspectSchema(path); err == nil || !strings.Contains(err.Error(), "regular database file") {
		t.Fatalf("inspect: %v", err)
	}
	if db, err := Open(path); err == nil {
		db.Close()
		t.Fatal("opened symlink")
	} else if !strings.Contains(err.Error(), "regular database file") {
		t.Fatal(err)
	}
}
