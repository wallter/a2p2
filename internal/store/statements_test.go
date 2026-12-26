package store

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
)

// keptIn lists the texts whose statements the connection of s keeps.
func keptIn(t *testing.T, s *Store) map[string]*statement {
	t.Helper()
	c, err := s.db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var out map[string]*statement
	if err := c.Raw(func(dc any) error { out = dc.(*keepConn).kept; return nil }); err != nil {
		t.Fatal(err)
	}
	return out
}

func numbers(t *testing.T, q interface {
	Query(string, ...any) (*sql.Rows, error)
}, text string, args ...any) (out []int) {
	t.Helper()
	out, err := scanAll(q, text, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func scanAll(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, text string, args ...any) (out []int, err error) {
	rows, err := q.Query(text, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

const upTo = `WITH RECURSIVE c(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM c WHERE n < ?) SELECT n FROM c`

func TestAStatementIsCompiledOnceAndUsedAgain(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	numbers(t, s.db, upTo, 3)
	first := keptIn(t, s)[upTo]
	if first == nil {
		t.Fatal("the statement was not kept")
	}
	if got := numbers(t, s.db, upTo, 5); len(got) != 5 || keptIn(t, s)[upTo] != first {
		t.Fatalf("read %v, the same statement %v", got, keptIn(t, s)[upTo] == first)
	}
}

func TestAQueryInsideTheRowsOfTheSameQueryReadsItsOwnRows(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	rows, err := tx.Query(upTo, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := 0
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		seen++
		if got := numbers(t, tx, upTo, n); n != seen || len(got) != n {
			t.Fatalf("row %d is %d, and the query inside read %v", seen, n, got)
		}
	}
	if err := rows.Err(); err != nil || seen != 4 {
		t.Fatalf("%d rows: %v", seen, err)
	}
}

func TestAKeptStatementWorksAfterItFailedOrWasLeftUnread(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	if _, err := s.db.Exec(`CREATE TABLE t (n INTEGER PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	put := func(n int) error {
		_, err := s.db.Exec(`INSERT INTO t VALUES (?)`, n)
		return err
	}
	if put(1) != nil || put(1) == nil || put(2) != nil {
		t.Fatal("want: written, refused as held, written")
	}
	var n int
	if err := s.db.QueryRow(upTo, 9).Scan(&n); err != nil || n != 1 { // reads one row of nine
		t.Fatal(n, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.db.QueryContext(ctx, upTo, 9); err == nil {
		t.Fatal("a query of a call that ended was answered")
	}
	if got := numbers(t, s.db, upTo, 2); len(got) != 2 {
		t.Fatal(got)
	}
	const all = `SELECT * FROM t WHERE n > ?`
	numbers(t, s.db, all, 0)
	if _, err := s.db.Exec(`DROP TABLE t; CREATE TABLE t (n INTEGER PRIMARY KEY); INSERT INTO t VALUES (7)`); err != nil {
		t.Fatal(err)
	}
	if got := numbers(t, s.db, all, 0); len(got) != 1 || got[0] != 7 {
		t.Fatal("after the table was made anew: ", got)
	}
}

func TestKeptStatementsAreBoundedAndNoPragmaIsKept(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	for i := range 2 * keptStatements {
		if got := numbers(t, s.db, fmt.Sprintf(`SELECT %d + ?`, i), 1); got[0] != i+1 {
			t.Fatal(i, got)
		}
	}
	if n := len(keptIn(t, s)); n != keptStatements {
		t.Fatalf("%d statements are kept, want %d", n, keptStatements)
	}
	const pragma = `PRAGMA user_version`
	numbers(t, s.db, pragma)
	if keptIn(t, s)[pragma] != nil {
		t.Fatal("a PRAGMA is kept")
	}
}
