package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"modernc.org/sqlite"
)

func TestAFaultStandsUntilAWriteWorksAndIsLoggedOnceInTenMinutes(t *testing.T) {
	var log bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	synctest.Test(t, func(t *testing.T) {
		s, _ := openTest(t)
		ctx := context.Background()
		readOnly := func(v string) {
			if _, err := s.db.Exec("PRAGMA query_only = " + v); err != nil {
				t.Fatal(err)
			}
		}
		write := func() error { return s.SetClockMark(ctx, ClockMark{Wall: time.Now()}) }
		readOnly("1")
		began := time.Now()
		for range 11 {
			var f *Fault
			if err := write(); !errors.As(err, &f) || f.Kind != FaultReadOnly || !errors.As(err, new(*sqlite.Error)) {
				t.Fatalf("a write to a read-only database: %v", err)
			}
			time.Sleep(time.Minute)
		}
		if f := s.TryWrite(ctx, false); f == nil || !f.Since.Equal(began) {
			t.Fatalf("it ended, or began anew: %+v", f)
		}
		if n := strings.Count(log.String(), "level=ERROR"); n != 2 {
			t.Fatalf("%d lines in 11 minutes:\n%s", n, &log)
		}
		readOnly("0")
		if f := s.TryWrite(ctx, false); f == nil {
			t.Fatal("tried again within ten seconds")
		}
		time.Sleep(faultTryEvery)
		if f := s.TryWrite(ctx, false); f != nil || s.Trouble() != nil {
			t.Fatalf("it stands though a write works: %+v", f)
		}
		if err := s.db.QueryRow(`SELECT name FROM sqlite_schema WHERE name = 'write_test'`).Scan(new(string)); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("the trial left its table: %v", err)
		}
		if es, _ := os.ReadDir(s.root); len(es) > 3 {
			t.Fatalf("the trial left a file: %v", es)
		}
	})
}

func TestAFullDiskMetByAFileOfTheHomeIsAFault(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	err := fileErr("write", s.FileFault(&os.PathError{Op: "write", Path: "p", Err: syscall.ENOSPC}))
	if f := s.Trouble(); f == nil || f.Kind != FaultFull || !errors.Is(err, f) {
		t.Fatalf("%v, standing %v", err, f)
	}
	if err := s.FileFault(os.ErrNotExist); errors.As(err, new(*Fault)) {
		t.Fatalf("a missing file is %v", err)
	}
}

func TestADatabaseThatIsDamagedIsToldAtOpenWithWhatToDo(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "a2p2.db")
	if err := os.WriteFile(path, bytes.Repeat([]byte("no database "), 100), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Open(path)
	if err == nil || !strings.HasPrefix(err.Error(), "the database in "+filepath.Dir(path)+" is damaged. Run a2p2 stop, keep a copy") {
		t.Fatalf("%v", err)
	}
}

func TestATrialDoesNotEndAFaultThatCameMeanwhile(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	full := func() { _ = s.FileFault(&os.PathError{Op: "write", Path: "p", Err: syscall.ENOSPC}) }
	full()
	before := s.Trouble()
	full() // while the trial of before runs
	if f := s.mended(before); f == nil || f != s.Trouble() {
		t.Fatalf("the newer fault was ended: %+v", f)
	}
	if f := s.mended(nil); f == nil {
		t.Fatal("a trial that began without a fault ended one")
	}
	if f := s.TryWrite(t.Context(), true); f != nil {
		t.Fatalf("it stands though a write works: %+v", f)
	}
}
