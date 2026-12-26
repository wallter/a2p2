package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// The kinds of Fault.
const (
	FaultFull     = "full"
	FaultReadOnly = "read_only"
	FaultIO       = "io"
	FaultDamaged  = "damaged"
)

const (
	faultLogEvery = 10 * time.Minute // one line in the log per kind
	faultTryEvery = 10 * time.Second
	faultTryBytes = 1 << 20 // free space that counts as room to write
	faultTryRow   = 64 << 10
)

// Fault is a failure of the disk that holds the home, not of what was asked.
// Every call of the store that meets one returns it, and it stands until a
// write works.
type Fault struct {
	Kind  string
	Home  string
	Since time.Time
	Err   error
}

func (f *Fault) Error() string { return f.Err.Error() }
func (f *Fault) Unwrap() error { return f.Err }

// What says what is wrong, and Do what a person can do about it.
func (f *Fault) What() string {
	switch f.Kind {
	case FaultFull:
		return "the disk that holds " + f.Home + " is full"
	case FaultReadOnly:
		return "a2p2 cannot write to " + f.Home + ": it is read-only"
	case FaultDamaged:
		return "the database in " + f.Home + " is damaged"
	}
	return "the disk that holds " + f.Home + " fails to read or write"
}

func (f *Fault) Do() string {
	const again = "a2p2 goes on by itself when it can write again"
	switch f.Kind {
	case FaultFull:
		return "Free some space on it; " + again
	case FaultReadOnly:
		return "Make the disk and the files in it writable; " + again
	case FaultDamaged:
		return "Run a2p2 stop, keep a copy of that folder, and restore a backup with a2p2 backup --restore FILE"
	}
	return "Check the disk; " + again
}

type faults struct {
	mu     sync.Mutex
	now    *Fault
	tried  time.Time
	logged map[string]time.Time
}

// Trouble is the fault that stands, or nil.
func (s *Store) Trouble() *Fault {
	s.faults.mu.Lock()
	defer s.faults.mu.Unlock()
	return s.faults.now
}

// fault marks err if the database failed for a reason of the disk.
func (s *Store) fault(err error) error {
	var se *sqlite.Error
	if err == nil || !errors.As(err, &se) {
		return err
	}
	switch code := se.Code(); {
	case code == sqlite3.SQLITE_IOERR_SHMSIZE, code&0xff == sqlite3.SQLITE_FULL:
		return s.stands(FaultFull, err)
	case code&0xff == sqlite3.SQLITE_READONLY:
		return s.stands(FaultReadOnly, err)
	case code&0xff == sqlite3.SQLITE_IOERR:
		return s.stands(FaultIO, err)
	case code&0xff == sqlite3.SQLITE_CORRUPT, code&0xff == sqlite3.SQLITE_NOTADB:
		return s.stands(FaultDamaged, err)
	}
	return err
}

// FileFault marks the error of writing a file of the home if the disk is full
// or read-only.
func (s *Store) FileFault(err error) error {
	if kind := diskFault(err); kind != "" {
		return s.stands(kind, err)
	}
	return err
}

func (s *Store) stands(kind string, err error) error {
	var f *Fault
	if errors.As(err, &f) {
		return err
	}
	now := time.Now()
	f = &Fault{Kind: kind, Home: s.root, Since: now, Err: err}
	s.faults.mu.Lock()
	defer s.faults.mu.Unlock()
	if old := s.faults.now; old != nil && old.Kind == kind {
		f.Since = old.Since
	}
	s.faults.now = f
	if last, ok := s.faults.logged[kind]; !ok || now.Sub(last) >= faultLogEvery {
		if s.faults.logged == nil {
			s.faults.logged = map[string]time.Time{}
		}
		s.faults.logged[kind] = now
		slog.Error("the store cannot be used: "+f.What()+". "+f.Do(), "err", err)
	}
	return f
}

// TryWrite writes to the disk and ends the fault that stands if that works.
// Unless now, it does so only while one stands, and not more often than every
// ten seconds.
func (s *Store) TryWrite(ctx context.Context, now bool) *Fault {
	s.faults.mu.Lock()
	f := s.faults.now
	if !now && (f == nil || time.Since(s.faults.tried) < faultTryEvery) {
		s.faults.mu.Unlock()
		return f
	}
	s.faults.tried = time.Now()
	s.faults.mu.Unlock()
	err := s.tryFile()
	if err == nil {
		err = s.tryRow(ctx)
	}
	if err != nil {
		if !errors.As(err, new(*Fault)) && ctx.Err() == nil {
			_ = s.stands(FaultIO, err)
		}
		return s.Trouble()
	}
	return s.mended(f)
}

// mended ends the fault f, which stood before a write worked, and returns the
// one that stands then.
func (s *Store) mended(f *Fault) *Fault {
	s.faults.mu.Lock()
	defer s.faults.mu.Unlock()
	if s.faults.now != f || f == nil || f.Kind == FaultDamaged { // one that came meanwhile, or that a write does not mend
		return s.faults.now
	}
	s.faults.now = nil
	slog.Info("the store can be written again", "was", f.Kind, "since", f.Since.Format(time.RFC3339))
	return nil
}

func (s *Store) tryFile() error {
	p := filepath.Join(s.root, tmpName())
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return s.FileFault(err)
	}
	defer os.Remove(p)
	_, err = f.Write(bytes.Repeat([]byte{1}, faultTryBytes))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return s.FileFault(err)
}

func (s *Store) tryRow(ctx context.Context) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		stateOf(tx).nothing = true
		for _, q := range []string{`CREATE TABLE write_test (x)`, `INSERT INTO write_test VALUES (zeroblob(?))`, `DROP TABLE write_test`} {
			args := []any{faultTryRow}
			if q[0] != 'I' {
				args = nil
			}
			if _, err := tx.Exec(q, args...); err != nil {
				return err
			}
		}
		return nil
	})
}

// LimitSize makes the database full at its size now, or lifts that: for tests.
func (s *Store) LimitSize(on bool) error {
	n := 1
	if !on {
		n = 1 << 30
	}
	return s.db.QueryRow("PRAGMA max_page_count = " + strconv.Itoa(n)).Scan(&n)
}
