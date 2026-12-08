package node

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

// The databases in testdata/releases/v0.4.0 were written by that tagged
// release's own code (scripts/release-db.sh runs
// testdata/releases/gen_test.go.txt in a copy of the tag's source): three
// machines of one room and a second room of one machine. Version 3 of the
// wire (D75) changes the identity, every signature and every id, so a
// database of a release before it cannot be continued; the test says what
// the current code does with it: it refuses it, with the message that tells
// the person to move the home aside, and leaves the file as it found it.
// The earlier releases (0.2 and 0.3) were refused the same way and their
// fixtures are gone (D89).
//
// testdata/releases/v0.5.0, v0.6.0 and v0.7.0 (home.sql each) are the other
// kind: the homes the real release binaries made (a2p2 status, then a2p2 stop, in
// an empty A2P2_HOME; `sqlite3 a2p2.db .dump`, then the two PRAGMA lines that
// give user_version and application_id). The current code must open both and
// its baseline must be the schema they have (D89).

// refusedReleases are the tagged releases whose databases the current code
// refuses; a missing directory fails the test.
var refusedReleases = []string{"v0.4.0"}

// keptReleases are the releases whose homes the current code opens.
var keptReleases = []string{"v0.5.0", "v0.6.0", "v0.7.0"}

// TestDatabasesFromEveryEarlierReleaseAreRefusedCleanlyAndLeftAsTheyWere
// loads the database of each machine as the 0.4 release left it and
// opens it with the current code: store.Open fails with ErrOldDatabase,
// whose text names the move-aside remedy, and the file is byte for byte
// what it was.
//
// Requirements: I5
func TestDatabasesFromEveryEarlierReleaseAreRefusedCleanlyAndLeftAsTheyWere(t *testing.T) {
	for _, v := range refusedReleases {
		dir := filepath.Join("testdata", "releases", v)
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("no databases for %s in testdata/releases (scripts/release-db.sh %s)", v, v)
		}
		t.Run(v, func(t *testing.T) {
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
					t.Fatalf("%s: a database of %s was opened", name, v)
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

// loadReleaseHome makes a database file from the home.sql of a release.
func loadReleaseHome(t *testing.T, tag string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "releases", tag, "home.sql"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "a2p2.db")
	db, err := sql.Open("sqlite", store.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(string(b)); err != nil {
		t.Fatalf("%s/home.sql: %v", tag, err)
	}
	return path
}

// schemaOf lists a database's schema: every table and index with its SQL,
// every column of every table (name, type, not null, default, key position),
// every index of every table, its version and its application id.
func schemaOf(t *testing.T, path string) []string {
	t.Helper()
	db, err := sql.Open("sqlite", store.FileURI(path)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var out []string
	rows, err := db.Query(`SELECT type, name, tbl_name, coalesce(sql, '') FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' ORDER BY type, name`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var typ, name, tbl, text string
		if err := rows.Scan(&typ, &name, &tbl, &text); err != nil {
			t.Fatal(err)
		}
		out = append(out, strings.Join([]string{typ, name, tbl, strings.Join(strings.Fields(text), " ")}, "|"))
		if typ == "table" {
			tables = append(tables, name)
		}
	}
	rows.Close()
	for _, tb := range tables {
		cols, err := db.Query(`SELECT cid, name, type, "notnull", coalesce(dflt_value, '<none>'), pk FROM pragma_table_info(?)`, tb)
		if err != nil {
			t.Fatal(err)
		}
		for cols.Next() {
			var cid, nn, pk int
			var name, typ, dflt string
			if err := cols.Scan(&cid, &name, &typ, &nn, &dflt, &pk); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprintf("column|%s|%d|%s|%s|%d|%s|%d", tb, cid, name, typ, nn, dflt, pk))
		}
		cols.Close()
		idx, err := db.Query(`SELECT name, "unique", origin, partial FROM pragma_index_list(?) ORDER BY name`, tb)
		if err != nil {
			t.Fatal(err)
		}
		for idx.Next() {
			var name, origin string
			var uniq, partial int
			if err := idx.Scan(&name, &uniq, &origin, &partial); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprintf("index|%s|%s|%d|%s|%d", tb, name, uniq, origin, partial))
		}
		idx.Close()
	}
	var v, app int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`PRAGMA application_id`).Scan(&app); err != nil {
		t.Fatal(err)
	}
	return append(out, fmt.Sprintf("version|%d|%d", v, app))
}

// TestBaselineEqualsAShippedHome: a fresh home made by the current code has
// exactly the schema of a home made by the real 0.5.0 and 0.6.0 releases (the kept homes at the baseline's schema version):
// the same tables, columns (in the same order), defaults, indexes, user
// version and application id. A home of either release therefore needs no
// step to be at the current schema (D89).
//
// Requirements: I5
func TestBaselineEqualsAShippedHome(t *testing.T) {
	// The baseline itself, not what Open makes of it: a step appended after
	// 18 changes the schema Open leaves, never the baseline.
	fresh := filepath.Join(t.TempDir(), "a2p2.db")
	text, version := store.BaselineSQL()
	db, err := sql.Open("sqlite", store.FileURI(fresh))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{text, fmt.Sprintf("PRAGMA user_version = %d", version), "PRAGMA application_id = 1630695475"} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	got := schemaOf(t, fresh)
	if len(got) < 100 {
		t.Fatalf("a fresh home has only %d schema lines", len(got))
	}
	// Only the homes at the baseline's own schema version are compared: a
	// home of a later release (0.7.0 is at 20) has steps the baseline does not,
	// and TestReleaseHomesOpen checks that opening it migrates it to the
	// schema of a fresh Open. At least one kept release must be at the baseline.
	wantVersion := fmt.Sprintf("version|%d|1630695475", version)
	compared := 0
	for _, tag := range keptReleases {
		want := schemaOf(t, loadReleaseHome(t, tag))
		if want[len(want)-1] != wantVersion {
			continue
		}
		compared++
		if !slices.Equal(got, want) {
			for i := 0; i < max(len(got), len(want)); i++ {
				var g, w string
				if i < len(got) {
					g = got[i]
				}
				if i < len(want) {
					w = want[i]
				}
				if g != w {
					t.Fatalf("the schema of a fresh home differs from %s at line %d:\nfresh: %s\n%s: %s", tag, i, g, tag, w)
				}
			}
		}
	}
	if compared == 0 {
		t.Fatalf("no kept release has a home at the baseline version %d", version)
	}
}

// TestReleaseHomesOpen: the homes the 0.5.0, 0.6.0 and 0.7.0 releases made open
// under the current code and read: the room and the human agent the first
// start made are there, the room replays from its signed log and is active
// with its original admin, and the schema is that of a fresh home.
//
// Requirements: I5
func TestReleaseHomesOpen(t *testing.T) {
	for _, tag := range keptReleases {
		t.Run(tag, func(t *testing.T) {
			path := loadReleaseHome(t, tag)
			s, err := store.Open(path)
			if err != nil {
				t.Fatalf("a home of %s was refused: %v", tag, err)
			}
			ctx := context.Background()
			rooms, err := s.LogRooms(ctx)
			if err != nil || len(rooms) != 1 || rooms[0].Label != "local" || rooms[0].Left {
				t.Fatalf("rooms of %s: %+v %v", tag, rooms, err)
			}
			agents, err := s.Agents(ctx)
			if err != nil || len(agents) != 1 || agents[0].Label != "human" {
				t.Fatalf("agents of %s: %+v %v", tag, agents, err)
			}
			if err := s.Check(ctx); err != nil {
				t.Fatal(err)
			}
			seed := sha256.Sum256([]byte("release home " + tag))
			r, err := OpenRooms(ctx, NewMachine(s, derive(seed[:]), MachineOpts{}))
			if err != nil {
				t.Fatalf("%s: %v", tag, err)
			}
			infos, err := r.List(ctx)
			if err != nil || len(infos) != 1 || !strings.HasPrefix(infos[0].Label, "local") || len(infos[0].Admins) != 1 || len(infos[0].Members) != 1 {
				t.Fatalf("%s: the room did not replay and open: %+v %v", tag, infos, err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			fresh := filepath.Join(t.TempDir(), "a2p2.db")
			f, err := store.Open(fresh)
			if err != nil {
				t.Fatal(err)
			}
			f.Close()
			if got, want := schemaOf(t, path), schemaOf(t, fresh); !slices.Equal(got, want) {
				t.Fatalf("%s: after opening, the schema is not that of a fresh home", tag)
			}
		})
	}
}
