package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// TestADatabaseWithAnotherProgramsApplicationIdIsMadeAnA2P2HomeAndOpensAgain:
// Open makes a database at version 0 an a2p2 home whatever application id
// it carries — "Anything else there (no file, a directory, another
// program's file or SQLite database) does not stop the open"
// (checkMisplaced) — and appID is "stored in the database header
// (PRAGMA application_id) by every database made by wire version 3"
// (store.go, above appID). The next Open must then accept it: only a
// database this version did not make — one with a schema version and no
// appID left by 0.4 or earlier — is refused as ErrOldDatabase. A home
// this version made at the baseline is not refused on its second open.
func TestADatabaseWithAnotherProgramsApplicationIdIsMadeAnA2P2HomeAndOpensAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a2p2.db")
	db, err := sql.Open("sqlite", fileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	// A database another program made: no schema version, its own
	// application id, a table of its own.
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
	if v != baselineVersion {
		t.Fatalf("after the first Open the home is at version %d, want %d", v, baselineVersion)
	}
	first.Close()
	second, err := Open(path)
	if err != nil {
		t.Fatalf("the second Open refused the home this version made at version %d: %v", baselineVersion, err)
	}
	second.Close()
}
