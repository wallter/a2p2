package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

type Store struct {
	testHook          func(point string) error
	summaryHook       func(point string)
	seedAddressedHook func(decoded int)

	db  *sql.DB
	wal string

	registerWindow int

	roomStreams, sendDecisions, allSendDecisions *sql.Stmt

	changes        atomic.Int64
	inboxChanges   atomic.Int64
	noPendingJoins atomic.Int64

	inboxShared atomic.Int64
	inboxLabels [4096]atomic.Int64
	reading     readingState
	views       roomViews

	// INVARIANT [K4]: Lock order: Rooms.mu -> Machine.mu -> fileMu|stageMu (never both) -> DB tx -> leaf locks (smu, fmu, Files.mu, resMu, texts.mu; never wait while held).
	root   string
	fileMu sync.Mutex

	unknownFiles atomic.Int64
	unknownBytes atomic.Int64

	vmu        sync.Mutex
	unverified map[[2]string]bool

	stageMu, resMu            sync.Mutex
	staging                   map[string]stageRes
	roomBudget, machineBudget int64

	texts  textCache
	starts streamStarts
	rooms  roomsKept
	faults faults
}

func (s *Store) Changes() int64 { return s.changes.Load() }

func (s *Store) InboxChanges() int64 { return s.inboxChanges.Load() }

func (s *Store) InboxVersion(label string) int64 {
	return max(s.inboxShared.Load(), s.inboxSlot(label).Load())
}

func (s *Store) inboxSlot(label string) *atomic.Int64 {
	return &s.inboxLabels[crc32.ChecksumIEEE([]byte(label))%uint32(len(s.inboxLabels))]
}

func Open(path string) (*Store, error) {
	return openWith(path, "FULL", Snapshot)
}

func OpenTest(path string) (*Store, error) {
	s, err := openWith(path, "OFF", Snapshot)
	if err == nil {
		s.rooms.check = true
	}
	return s, err
}

func openWith(path, syncMode string, snapshot snapshotFunc) (*Store, error) {
	v, err := checkSchemaRange(path)
	if err != nil {
		return nil, err
	}
	if v > 0 && v < latestVersion() {
		if err := copyBeforeUpgrade(path, v, snapshot); err != nil {
			return nil, fmt.Errorf("migrate %s: %w", path, err)
		}
	}
	dsn := fileURI(path) + "?_txlock=immediate" +
		"&_pragma=journal_mode(WAL)&_pragma=synchronous(" + syncMode + ")" +
		"&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)" +

		"&_pragma=secure_delete(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}

	db.SetMaxOpenConns(1)
	s := &Store{db: db, wal: path + "-wal", root: filepath.Dir(path)}
	if err := s.migrate(); err != nil {
		db.Close()
		var f *Fault
		if errors.As(s.fault(err), &f) {
			return nil, fmt.Errorf("%s. %s (%w)", f.What(), f.Do(), err)
		}
		return nil, fmt.Errorf("migrate %s: %w", path, err)
	}
	for q, st := range map[string]**sql.Stmt{sqlRoomStreams: &s.roomStreams, sendDecisions: &s.sendDecisions, allSendDecisions: &s.allSendDecisions} {
		if *st, err = db.Prepare(q); err != nil {
			db.Close()
			return nil, fmt.Errorf("prepare inbox queries: %w", err)
		}
	}
	return s, nil
}

func FileURI(path string) string { return fileURI(path) }

func fileURI(path string) string {
	p := filepath.ToSlash(path)
	if filepath.VolumeName(path) != "" && !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	var b strings.Builder
	b.WriteString("file:")
	if strings.HasPrefix(p, "/") {
		b.WriteString("//")
	}
	const hex = "0123456789ABCDEF"
	for i := 0; i < len(p); i++ {
		switch c := p[i]; {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', strings.IndexByte("-._~/:", c) >= 0:
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	return b.String()
}

func (s *Store) Close() error {
	s.noPendingJoins.Store(-1)
	return s.db.Close()
}

// Scrub empties the write-ahead log, so that no removed text stays in it.
func (s *Store) Scrub(ctx context.Context) error {
	// WHY: a TRUNCATE checkpoint restarts an empty log too, which other connections see as a commit.
	st, err := os.Stat(s.wal)
	if errors.Is(err, fs.ErrNotExist) || err == nil && st.Size() == 0 {
		return ctx.Err()
	}
	var busy, logFrames, moved int
	if err := s.db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &moved); err != nil {
		return s.fault(err)
	}
	if busy != 0 {
		return ErrScrubIncomplete
	}
	return nil
}

var ErrScrubIncomplete = errors.New("store: SQLite could not truncate the write-ahead log because it was busy")

func (s *Store) Check(ctx context.Context) error {
	var res string
	if err := s.db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&res); err != nil {
		return err
	}
	if res != "ok" {
		return errors.New(res)
	}
	return nil
}

func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	return s.fault(s.commit(ctx, fn))
}

func (s *Store) commit(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	ts := &txState{s: s, write: true}
	txStates.Store(tx, ts)
	defer txStates.Delete(tx)
	if err := fn(tx); err != nil {
		tx.Rollback()
		return endedBy(ctx, err)
	}
	if ts.nothing {
		return endedBy(ctx, tx.Commit())
	}
	version := s.changes.Add(1)
	if !ts.inboxUnchanged {
		s.inboxChanges.Store(version)
		s.views.changed(ts, version)
		if ts.inboxLabel == "" {
			s.inboxShared.Store(version)
		} else {
			s.inboxSlot(ts.inboxLabel).Store(version)
		}
	}
	if len(ts.notes) == 0 && len(ts.drop) == 0 {
		return endedBy(ctx, tx.Commit())
	}

	s.texts.mu.Lock()
	defer s.texts.mu.Unlock()
	if err := tx.Commit(); err != nil {
		s.texts.dropped()
		return endedBy(ctx, err)
	}
	s.texts.committed(ts)
	return nil
}

func endedBy(ctx context.Context, err error) error {
	if err != nil && ctx.Err() != nil && (errors.Is(err, sql.ErrTxDone) || isRowsClosed(err)) {
		return ctx.Err()
	}
	return err
}

const rowsClosedText = "sql: Rows are closed"

func isRowsClosed(err error) bool { return err.Error() == rowsClosedText }

func ms(t time.Time) int64     { return t.UnixMilli() }
func fromMS(v int64) time.Time { return time.UnixMilli(v).UTC() }
func jsonText(v any) string    { b, _ := json.Marshal(v); return string(b) }
