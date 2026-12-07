package node

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

// The databases in testdata/releases/<tag>/ were written by that tagged
// release's own code (scripts/release-db.sh runs
// testdata/releases/gen_test.go.txt in a copy of the tag's source): three
// machines of one room and a second room of one machine.
//
// Before wire version 3 (D75) these were opened, replayed and kept
// working by every later release. Version 3 changes the identity, every
// signature and every id, so a database of a release before it cannot be
// continued. The test now says what the current code does with each: it
// refuses it, with the message that tells the person to move the home
// aside, and leaves the file as it found it.

// compatReleases are the tagged releases whose databases must be in
// testdata/releases. A release is added here when its databases are
// committed (docs/RELEASING.md); a missing one fails the test.
var compatReleases = []string{"v0.2.0", "v0.2.1", "v0.2.2", "v0.2.3", "v0.3.0", "v0.4.0"}

// TestDatabasesFromEveryEarlierReleaseAreRefusedCleanlyAndLeftAsTheyWere
// loads the database of each machine as each tagged release left it and
// opens it with the current code: store.Open fails with ErrOldDatabase,
// whose text names the move-aside remedy, and the file is byte for byte
// what it was. A database of version 3 is the one the current code makes.
//
// Requirements: I5
func TestDatabasesFromEveryEarlierReleaseAreRefusedCleanlyAndLeftAsTheyWere(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("testdata", "releases", "v*"))
	if err != nil {
		t.Fatal(err)
	}
	var have []string
	for _, d := range dirs {
		have = append(have, filepath.Base(d))
	}
	for _, v := range compatReleases {
		if !slices.Contains(have, v) {
			t.Errorf("no databases for %s in testdata/releases (scripts/release-db.sh %s)", v, v)
		}
	}
	if t.Failed() {
		t.FailNow()
	}
	for _, dir := range dirs {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			for _, name := range []string{"a", "b", "c"} {
				b, err := os.ReadFile(filepath.Join(dir, name+".sql"))
				if err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(t.TempDir(), "a2p2.db")
				db, err := sql.Open("sqlite", store.FileURI(path))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := db.Exec(string(b)); err != nil {
					db.Close()
					t.Fatalf("%s/%s.sql: %v", dir, name, err)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
				before, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				s, err := store.Open(path)
				if err == nil {
					s.Close()
					t.Fatalf("%s: a database of %s was opened", name, filepath.Base(dir))
				}
				if !errors.Is(err, store.ErrOldDatabase) || !strings.Contains(err.Error(), "move the home aside") {
					t.Fatalf("%s: got %v", name, err)
				}
				if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
					t.Fatalf("%s: the refused database was changed", name)
				}
			}
		})
	}
}
