package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// home27 makes the home a2p2 v0.19.0 left in testdata/v27home.sql, then runs extra.
func home27(t *testing.T, extra string) string {
	t.Helper()
	text, err := os.ReadFile("testdata/v27home.sql")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "a2p2.db")
	withDB(t, path, func(db *sql.DB) {
		if _, err := db.Exec(string(text) + extra); err != nil {
			t.Fatal(err)
		}
	})
	return path
}

func withDB(t *testing.T, path string, fn func(*sql.DB)) {
	t.Helper()
	db, err := sql.Open("sqlite", fileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	fn(db)
}

// rowsOf returns each row as text, sorted.
func rowsOf(t *testing.T, db *sql.DB, query string) []string {
	t.Helper()
	rows, err := db.Query(query)
	if err != nil {
		t.Fatal(query, err)
	}
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(query, err)
	}
	out, err := scanRows(rows, func(rows *sql.Rows) (string, error) {
		vals, ptrs := make([]any, len(cols)), make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		err := rows.Scan(ptrs...)
		return fmt.Sprintf("%q", vals), err
	})
	if err != nil {
		t.Fatal(query, err)
	}
	slices.Sort(out)
	return out
}

func schemaOf(t *testing.T, db *sql.DB) string {
	t.Helper()
	all := rowsOf(t, db, `SELECT name, sql FROM sqlite_master WHERE sql IS NOT NULL`)
	for i := range all {
		all[i] = strings.ReplaceAll(strings.Join(strings.Fields(all[i]), ""), `\n`, "")
	}
	return strings.Join(all, "\n")
}

func tablesOf(t *testing.T, db *sql.DB) []string {
	t.Helper()
	ns, err := queryStrings(db, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	return ns
}

func columnsOf(t *testing.T, db *sql.DB, table string) []string {
	t.Helper()
	ns, err := queryStrings(db, `SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		t.Fatal(err)
	}
	return ns
}

func TestAHomeOfVersion27IsBroughtUpWithEveryRowAndMatchesANewHome(t *testing.T) {
	t.Parallel()
	path := home27(t, "")
	before := map[string][]string{}
	columns := map[string]string{}
	var fresh string
	s, _ := openTest(t)
	fresh = schemaOf(t, s.db)
	withDB(t, path, func(old *sql.DB) {
		for _, table := range tablesOf(t, s.db) {
			if slices.Contains([]string{"sessions", "grants", "remote_log", "clock"}, table) {
				continue
			}
			held := columnsOf(t, old, table)
			common := slices.DeleteFunc(columnsOf(t, s.db, table), func(c string) bool { return !slices.Contains(held, c) })
			columns[table] = strings.Join(common, ", ")
			before[table] = rowsOf(t, old, `SELECT `+columns[table]+` FROM `+table)
			if len(before[table]) == 0 {
				t.Errorf("the fixture has no row in %s", table)
			}
		}
	})
	m, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if got := schemaOf(t, m.db); got != fresh {
		t.Errorf("schemas differ:\nnew home:\n%s\nafter the step:\n%s", fresh, got)
	}
	for table, want := range before {
		got := rowsOf(t, m.db, `SELECT `+columns[table]+` FROM `+table)
		switch table {
		case "levels", "cursors": // tests of their own
			continue
		case "agents": // a time equal to the registration's was no call
			var active int
			if err := m.db.QueryRow(`SELECT last_active_at FROM agents WHERE label = 'old'`).Scan(&active); err != nil || active != 0 {
				t.Errorf("old: active %d, %v", active, err)
			}
			old := func(row string) bool { return strings.Contains(row, `"old"`) }
			got, want = slices.DeleteFunc(got, old), slices.DeleteFunc(want, old)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s after the step:\n%s\nwant:\n%s", table, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	if err := m.Check(context.Background()); err != nil {
		t.Error(err)
	}
}

func TestTheStepKeepsEveryLevelInOneRowPerAgentAndItsExceptions(t *testing.T) {
	t.Parallel()
	const gone = "r_e24117cb1d807824e89188a9c1dcf3cf" // left before the step
	path := home27(t, `INSERT INTO registrations VALUES ('older'); -- registered before D165, and no room since`)
	// What v0.19.0 read: the room's row, else the default, else all.
	const effective = `SELECT r.agent, o.id, coalesce((SELECT level FROM levels WHERE agent = r.agent AND room = o.id),
		(SELECT level FROM levels WHERE agent = r.agent AND room = ''), 'all') FROM registrations r, rooms o WHERE o.left_at = 0`
	// What v0.19.0 started a later room at.
	const next = `SELECT agent, coalesce((SELECT level FROM levels l WHERE l.agent = r.agent AND l.room = ''),
		CASE agent WHEN 'human' THEN 'all' ELSE 'addressed' END) FROM registrations r`
	var levels, later []string
	withDB(t, path, func(db *sql.DB) { levels, later = rowsOf(t, db, effective), rowsOf(t, db, next) })
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := rowsOf(t, s.db, effective); !slices.Equal(got, levels) {
		t.Fatalf("levels after the step:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(levels, "\n"))
	}
	inRoom := func(room string) (out []string) {
		t.Helper()
		if err := s.View(context.Background(), func(rd *Reader) error {
			agents, err := queryStrings(rd.tx, `SELECT agent FROM registrations ORDER BY agent`)
			for _, a := range agents {
				l, err := rd.Level(a, room)
				if err != nil {
					return err
				}
				out = append(out, fmt.Sprintf("%q", []any{a, l}))
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, room := range []string{testRoom, gone} { // a new room, and one joined again
		if _, err := s.CreateLogRoom(context.Background(), room, "later", testCreate(t), nil, t0); err != nil {
			t.Fatal(err)
		}
		if got := inRoom(room); !slices.Equal(got, later) {
			t.Fatalf("levels in a later room:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(later, "\n"))
		}
	}
	if extra := rowsOf(t, s.db, `SELECT * FROM levels l WHERE room <> '' AND level =
		coalesce((SELECT level FROM levels d WHERE d.agent = l.agent AND d.room = ''), 'all')`); len(extra) != 0 {
		t.Fatalf("rows that say what the default says: %v", extra)
	}
	if none := rowsOf(t, s.db, `SELECT agent FROM registrations WHERE agent <> 'human'
		AND agent NOT IN (SELECT agent FROM levels WHERE room = '')`); len(none) != 0 {
		t.Fatalf("agents without a default: %v", none)
	}
}

func TestAStepThatFailsLeavesTheHomeAtVersion27AsItWas(t *testing.T) {
	t.Parallel()
	// The table is in the way of the last statement of the step.
	path := home27(t, `CREATE TABLE sessions (x)`)
	dump := func() (out string) {
		withDB(t, path, func(db *sql.DB) {
			out = schemaOf(t, db) + strings.Join(rowsOf(t, db, `PRAGMA user_version`), "")
			for _, table := range tablesOf(t, db) {
				out += table + strings.Join(rowsOf(t, db, `SELECT * FROM `+table), "\n")
			}
		})
		return out
	}
	before := dump()
	if s, err := Open(path); err == nil {
		s.Close()
		t.Fatal("the step did not fail")
	}
	if dump() != before {
		t.Fatal("the failed step changed the home")
	}
	if r, err := InspectSchema(path); err != nil || r.Version != 27 {
		t.Fatalf("%+v %v", r, err)
	}
	withDB(t, path, func(db *sql.DB) {
		if _, err := db.Exec(`DROP TABLE sessions`); err != nil {
			t.Fatal(err)
		}
	})
	s, err := Open(path)
	if err != nil {
		t.Fatalf("the next start: %v", err)
	}
	s.Close()
}
