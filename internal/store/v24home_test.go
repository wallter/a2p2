package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// v24home is a home a2p2 made at schema version 24, before the schema
// started again at 25 (D110), as SQL text: the schema of that version
// and what it held (a room and a message and the rows beside them). The
// test builds the .db from it and opens it; no keys are in it.
const v24home = "testdata/v24home.sql"

// TestAHomeOfVersion24BroughtTo25MatchesANewHomeAndKeepsItsRows: a home
// made new and a copy of the v24 home brought to 25 hold the same schema
// — every table and index as the code reads and writes it, and nothing
// else (D110) — and the v24 copy keeps its rows, the rooms and the
// message.
func TestAHomeOfVersion24BroughtTo25MatchesANewHomeAndKeepsItsRows(t *testing.T) {
	fresh, err := Open(filepath.Join(t.TempDir(), "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()

	text, err := os.ReadFile(v24home)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "a2p2.db")
	db, err := sql.Open("sqlite", fileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(text)); err != nil {
		t.Fatalf("build the home of version 24: %v", err)
	}
	// a file send that expired under version 24 kept its text; one still
	// waiting keeps it
	for _, r := range []struct{ id, state string }{{"r_expired", "declined"}, {"r_waiting", "pending"}} {
		if _, err := db.Exec(`INSERT INTO requests (id, kind, room, node, name, role, action, history, seconds, created_at, state, draft)
			VALUES (?, 'send_files', 'r', 'n', '', '', '', 0, '', 1, ?, '{"text":"secret plan","files":[]}')`, r.id, r.state); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	migrated, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	for id, want := range map[string]bool{"r_expired": false, "r_waiting": true} {
		var draft string
		if err := migrated.db.QueryRow(`SELECT draft FROM requests WHERE id = ?`, id).Scan(&draft); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(draft, "secret plan") != want || !strings.Contains(draft, `"files"`) {
			t.Fatalf("%s after the step: %s", id, draft)
		}
	}

	var v int
	if err := migrated.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != latestVersion() {
		t.Fatalf("version after the step: %d %v, want %d", v, err, latestVersion())
	}
	if a, b := schemaOf(t, fresh), schemaOf(t, migrated); fmt.Sprint(a) != fmt.Sprint(b) {
		t.Fatalf("schemas differ:\n new: %v\n 24:  %v", a, b)
	}
	for _, tbl := range tablesOf(t, migrated) {
		if a, b := pragmaRows(t, fresh, `PRAGMA table_info('`+tbl+`')`), pragmaRows(t, migrated, `PRAGMA table_info('`+tbl+`')`); fmt.Sprint(a) != fmt.Sprint(b) {
			t.Fatalf("table_info of %s differs:\n new: %v\n 24:  %v", tbl, a, b)
		}
		if a, b := pragmaRows(t, fresh, `PRAGMA index_list('`+tbl+`')`), pragmaRows(t, migrated, `PRAGMA index_list('`+tbl+`')`); fmt.Sprint(a) != fmt.Sprint(b) {
			t.Fatalf("index_list of %s differs:\n new: %v\n 24:  %v", tbl, a, b)
		}
	}
	// The v24 copy keeps its rows: the two rooms and the message in the
	// local one, as the home of version 24 held them.
	var ids []string
	rows, err := migrated.db.Query(`SELECT id FROM rooms ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	if want := []string{"r_63df50394b47c7efbb1189eb13599687", "r_665250dae208f2736956d928e9701e2e"}; fmt.Sprint(ids) != fmt.Sprint(want) {
		t.Fatalf("rooms after the step: %v, want %v", ids, want)
	}
	var n int
	if err := migrated.db.QueryRow(`SELECT count(*) FROM records WHERE room = 'r_665250dae208f2736956d928e9701e2e'
		AND id = '16fc32d8bac6a41243f893cfc04392f48e94e3b7897228e709f8c3e76a229c0c' AND kind = 'message'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("the message after the step: %d %v", n, err)
	}
}

// schemaOf is every table and index of s as its CREATE text, by name.
// Whitespace is dropped from the text: it carries no meaning in a CREATE
// statement (no default in a schema holds a space), and a table SQLite
// re-wrote when a step added and dropped its columns is spaced apart
// from the same schema made in one step.
func schemaOf(t *testing.T, s *Store) map[string]string {
	t.Helper()
	rows, err := s.db.Query(`SELECT name, sql FROM sqlite_master WHERE sql IS NOT NULL ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var name, sql string
		if err := rows.Scan(&name, &sql); err != nil {
			t.Fatal(err)
		}
		out[name] = strings.Join(strings.Fields(sql), "")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// tablesOf lists the tables of s, by name.
func tablesOf(t *testing.T, s *Store) []string {
	t.Helper()
	rows, err := s.db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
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
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// pragmaRows is the rows of one PRAGMA, every value as a string.
func pragmaRows(t *testing.T, s *Store, pragma string) []string {
	t.Helper()
	rows, err := s.db.Query(pragma)
	if err != nil {
		t.Fatal(pragma, err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(pragma, err)
	}
	var out []string
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(pragma, err)
		}
		parts := make([]string, len(cols))
		for i, v := range vals {
			parts[i] = fmt.Sprint(v)
		}
		out = append(out, strings.Join(parts, "|"))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(pragma, err)
	}
	return out
}
