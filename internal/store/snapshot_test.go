package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// contents is every table of the database file at path, as text.
func contents(t *testing.T, path string) (rows []string) {
	t.Helper()
	withDB(t, path, func(db *sql.DB) {
		for _, table := range tablesOf(t, db) {
			rows = append(rows, table)
			rows = append(rows, rowsOf(t, db, `SELECT * FROM `+table)...)
		}
		// The newest-records window depends on rowids keeping their order.
		rows = append(rows, rowsOf(t, db, `SELECT rowid, id FROM records`)...)
	})
	return rows
}

func privateFile(t *testing.T, path string) {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("%s has mode %o", path, st.Mode().Perm())
	}
}

func openAndClose(t *testing.T, path string) {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestAfterAnUpgradeACopyWithTheOldSchemaAndEveryRowOpens(t *testing.T) {
	t.Parallel()
	path := home27(t, "")
	dir := filepath.Dir(path)

	// The last writes of the old version are still only in the write-ahead log.
	old, err := sql.Open("sqlite", fileURI(path)+"?_pragma=journal_mode(WAL)&_pragma=wal_autocheckpoint(0)")
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if _, err := old.Exec(`INSERT INTO registrations (agent) VALUES ('only-in-the-log')`); err != nil {
		t.Fatal(err)
	}
	before := contents(t, path)

	openAndClose(t, path)

	c, ok := LatestUpgradeCopy(dir)
	if !ok || c.Version != 27 || filepath.Base(c.Path) != "before-upgrade-27.db" {
		t.Fatalf("copy = %+v, %v", c, ok)
	}
	privateFile(t, c.Path)
	if r, err := InspectSchema(c.Path); err != nil || r.Version != 27 {
		t.Fatalf("%+v %v", r, err)
	}
	rows := contents(t, c.Path)
	if !slices.Equal(rows, before) {
		t.Fatal("the copy does not hold what the home held before the upgrade")
	}
	if !strings.Contains(strings.Join(rows, "\n"), "only-in-the-log") {
		t.Fatal("the copy lacks what was in the write-ahead log")
	}
}

func TestACurrentOrNewHomeIsNotCopied(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "a2p2.db")
	fail := func(context.Context, string, string) error { return errors.New("no copy is due") }
	for range 2 {
		s, err := openWith(path, "OFF", fail)
		if err != nil {
			t.Fatal(err)
		}
		s.Close()
	}
	if _, ok := LatestUpgradeCopy(filepath.Dir(path)); ok {
		t.Fatal("a copy was made")
	}
}

func TestAFullDiskDuringTheCopyRefusesTheUpgradeAndLeavesTheHome(t *testing.T) {
	t.Parallel()
	path := home27(t, "")
	dir := filepath.Dir(path)
	before := contents(t, path)
	full := func(_ context.Context, _, dst string) error {
		if err := os.WriteFile(dst, []byte("half a database"), 0o600); err != nil {
			t.Fatal(err)
		}
		return errors.New("database or disk is full (13)")
	}
	s, err := openWith(path, "OFF", full)
	if err == nil {
		s.Close()
		t.Fatal("upgraded without a way back")
	}
	for _, want := range []string{"did not upgrade", "Free space", "MB", "disk is full"} {
		if !errors.Is(err, ErrNoUpgradeCopy) || !strings.Contains(err.Error(), want) {
			t.Fatalf("got %v, want %q in it", err, want)
		}
	}
	if r, err := InspectSchema(path); err != nil || r.Version != 27 || !slices.Equal(contents(t, path), before) {
		t.Fatal("the home changed")
	}
	left, _ := filepath.Glob(filepath.Join(dir, "before-upgrade*"))
	if len(left) != 0 {
		t.Fatalf("left %v", left)
	}
}

func TestACrashBetweenTheCopyAndTheUpgradeIsFollowedByAWholeUpgrade(t *testing.T) {
	t.Parallel()
	path := home27(t, "")
	dir := filepath.Dir(path)
	before := contents(t, path)
	// The state a start leaves that died after its copy, and one that died while copying.
	if err := copyBeforeUpgrade(path, 27, Snapshot); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, upgradeCopyTemp), []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	openAndClose(t, path)
	left, _ := filepath.Glob(filepath.Join(dir, "before-upgrade*"))
	if len(left) != 1 || filepath.Base(left[0]) != "before-upgrade-27.db" {
		t.Fatalf("left %v", left)
	}
	if !slices.Equal(contents(t, left[0]), before) {
		t.Fatal("the copy does not hold what the home held before the upgrade")
	}
}

func TestOnlyTheNewestUpgradeCopyIsKeptAndItGoesAfterItsTime(t *testing.T) {
	t.Parallel()
	path := home27(t, "")
	dir := filepath.Dir(path)
	older := filepath.Join(dir, "before-upgrade-24.db")
	if err := os.WriteFile(older, []byte("older"), 0o600); err != nil {
		t.Fatal(err)
	}
	openAndClose(t, path)
	if _, err := os.Stat(older); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the older copy is still there")
	}
	c, _ := LatestUpgradeCopy(dir)
	if err := DropOldUpgradeCopy(dir, c.Made.Add(UpgradeCopyKeep-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, ok := LatestUpgradeCopy(dir); !ok {
		t.Fatal("removed too early")
	}
	if err := DropOldUpgradeCopy(dir, c.Made.Add(UpgradeCopyKeep+time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, ok := LatestUpgradeCopy(dir); ok {
		t.Fatal("still there")
	}
}
