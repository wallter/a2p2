package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestADatabaseWithAnotherProgramsApplicationIdIsMadeAnA2P2HomeAndOpensAgain(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "a2p2.db")
	db, err := sql.Open("sqlite", fileURI(path))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := db.Exec(`CREATE TABLE notes (t TEXT); PRAGMA application_id = 99`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	first, err := Open(path)
	if err != nil {
		t.Fatalf("the first Open refused the file: %v", err)
	}
	var v int
	first.db.QueryRow(`PRAGMA user_version`).Scan(&v)
	if v != latestVersion() {
		t.Fatalf("after the first Open the home is at version %d, want %d", v, latestVersion())
	}
	first.Close()
	second, err := Open(path)
	if err != nil {
		t.Fatalf("the second Open refused the home this version made at version %d: %v", latestVersion(), err)
	}
	second.Close()
}

func TestAnotherProgramsDatabaseThatCannotBeMadeAHomeIsLeftAsItWas(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "a2p2.db")
	db, err := sql.Open("sqlite", fileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE agents (x TEXT); PRAGMA application_id = 99`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if s, err := Open(path); err == nil {
		s.Close()
		t.Fatal("a file whose agents table is in the way was made a home")
	}
	db, err = sql.Open("sqlite", fileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var app, v int
	db.QueryRow(`PRAGMA application_id`).Scan(&app)
	db.QueryRow(`PRAGMA user_version`).Scan(&v)
	if app != 99 || v != 0 {
		t.Fatalf("after the refused open: application id %d, version %d; want 99, 0", app, v)
	}
}
