package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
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

const oldestVersion = 24

var migrations = []string{
	dropDeadStep,
	headsStep,
	missingStep,
}

const missingStep = `CREATE INDEX IF NOT EXISTS records_missing ON records(created, id, room) WHERE reason = 'missing';`

type Store struct {
	txHook            atomic.Pointer[func(write bool, began time.Time)]
	testHook          func(point string) error
	summaryHook       func(point string)
	seedAddressedHook func(decoded int)

	db *sql.DB

	registerWindow int

	caughtUp, sendDecisions *sql.Stmt

	changes        atomic.Int64
	inboxChanges   atomic.Int64
	noPendingJoins atomic.Int64

	inboxShared atomic.Int64
	inboxLabels [4096]atomic.Int64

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

	texts textCache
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
	return openWith(path, "FULL")
}

func OpenTest(path string) (*Store, error) {
	return openWith(path, "OFF")
}

func openWith(path, syncMode string) (*Store, error) {
	if err := checkMisplaced(path); err != nil {
		return nil, err
	}
	if err := checkSchemaRange(path); err != nil {
		return nil, err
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
	s := &Store{db: db, root: filepath.Dir(path)}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate %s: %w", path, err)
	}
	if s.caughtUp, err = db.Prepare(caughtUp); err == nil {
		s.sendDecisions, err = db.Prepare(sendDecisions)
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("prepare inbox queries: %w", err)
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

func misplacedPath(path string) (string, bool) {
	p := filepath.ToSlash(path)
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		if p[i] == '%' && i+2 < len(p) && isHex(p[i+1]) && isHex(p[i+2]) {
			c := unhex(p[i+1])<<4 | unhex(p[i+2])
			if c == 0 {
				break
			}
			b.WriteByte(c)
			i += 2
			continue
		}
		b.WriteByte(p[i])
	}
	old := filepath.FromSlash(b.String())
	return old, old != path
}

func isHex(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

func unhex(c byte) byte {
	switch {
	case c <= '9':
		return c - '0'
	case c <= 'F':
		return c - 'A' + 10
	}
	return c - 'a' + 10
}

func checkMisplaced(path string) error {
	old, ok := misplacedPath(path)
	if !ok {
		return nil
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	version, ok := isA2P2Database(old)
	if !ok {
		return nil
	}
	return fmt.Errorf("%q is an a2p2 database (schema version %d), at the path a2p2 0.2.3 and earlier opened "+
		"for %q: they cut a path at its '?' or '#' and decoded its '%%'. If it is this home's, stop a2p2 and "+
		"move it, with its %q and %q files if they exist, to %q (and %q, %q), which must not exist yet; then start "+
		"again. If it is not, move it away from %q",
		old, version, path, old+"-wal", old+"-shm", path, path+"-wal", path+"-shm", old)
}

func isA2P2Database(path string) (int, bool) {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return 0, false
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	head := make([]byte, 16)
	_, err = io.ReadFull(f, head)
	f.Close()
	if err != nil || string(head) != "SQLite format 3\x00" {
		return 0, false
	}
	db, err := sql.Open("sqlite", fileURI(path)+"?mode=ro")
	if err != nil {
		return 0, false
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var v, n int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v < 1 {
		return 0, false
	}
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name IN ('meta', 'rooms', 'agents')`).Scan(&n); err != nil || n != 3 {
		return 0, false
	}
	return v, true
}

func (s *Store) Close() error {
	s.noPendingJoins.Store(-1)
	return s.db.Close()
}

func (s *Store) Scrub(ctx context.Context) error {

	var busy, logFrames, moved int
	if err := s.db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &moved); err != nil {
		return err
	}
	if busy != 0 {
		return ErrScrubIncomplete
	}
	return nil
}

var ErrScrubIncomplete = errors.New("store: SQLite could not truncate the write-ahead log because it was busy")

const appID = 0x61327033

var ErrOldDatabase = errors.New("this a2p2 database was made by a2p2 0.4 or earlier, whose Ed25519 key and wire " +
	"version 2 this version cannot use; neither it nor its write-ahead log was changed. Stop any a2p2 daemon using it, move the " +
	"home aside (for example: mv ~/.a2p2 ~/.a2p2-v2) and start again: rooms are joined again with new invites")

var ErrOldSchema = fmt.Errorf("this database needs an older a2p2. This build requires schema %d or later. "+
	"The database is unchanged. Keep using the previous binary with this home, or stop a2p2 and move the home aside to start fresh", oldestVersion)

var ErrNewSchema = errors.New("the database schema is newer than this build supports. Upgrade a2p2 before using this home")

func newerSchema(v int) error {
	return fmt.Errorf("database is version %d, this binary understands %d: %w", v, latestVersion(), ErrNewSchema)
}

type SchemaReport struct {
	Version int    `json:"version"`
	Oldest  int    `json:"oldest"`
	Latest  int    `json:"latest"`
	Status  string `json:"status"`
}

func latestVersion() int { return oldestVersion + len(migrations) }

func InspectSchema(path string) (SchemaReport, error) {
	v, err := readSchema(path)
	if err != nil {
		return SchemaReport{}, err
	}
	if v <= 0 {
		return SchemaReport{}, fmt.Errorf("%s: missing or unrecognized a2p2 schema", path)
	}
	r := SchemaReport{Version: v, Oldest: oldestVersion, Latest: latestVersion(), Status: "current"}
	switch {
	case v < r.Oldest:
		r.Status = "too_old"
	case v > r.Latest:
		r.Status = "too_new"
	case v < r.Latest:
		r.Status = "migration_required"
	}
	return r, nil
}

func checkSchemaRange(path string) error {
	v, err := readSchema(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if v > latestVersion() {
		return newerSchema(v)
	}
	if v > 0 && v < oldestVersion {
		return fmt.Errorf("%s (schema %d): %w", path, v, ErrOldSchema)
	}
	return nil
}

func readSchema(path string) (int, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, fmt.Errorf("%s: expected a regular database file", path)
	}

	_, walErr := os.Lstat(path + "-wal")
	if walErr != nil && !errors.Is(walErr, fs.ErrNotExist) {
		return 0, walErr
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	var head [100]byte
	_, err = io.ReadFull(f, head[:])
	f.Close()
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return 0, err
	}
	if err != nil || string(head[:16]) != "SQLite format 3\x00" {
		return 0, nil
	}
	// WHY: SQLite header offsets 60:64=user_version, 68:72=application_id, 18:20=WAL format (2,2).
	v := int(int32(binary.BigEndian.Uint32(head[60:64])))
	app := binary.BigEndian.Uint32(head[68:72])

	if walErr != nil && head[18] == 2 && head[19] == 2 {
		if _, err := os.Lstat(path + "-wal"); errors.Is(err, fs.ErrNotExist) {
			return checkedVersion(path, v, app)
		} else if err != nil {
			return 0, err
		}
	}
	db, err := sql.Open("sqlite", fileURI(path)+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return 0, fmt.Errorf("%s: read its version: %w", path, err)
	}
	defer db.Close()

	tx, err := db.Begin()
	if err != nil {
		return 0, fmt.Errorf("%s: read its version: %w", path, err)
	}
	defer tx.Rollback()
	var ev int
	var eapp int64
	if err := tx.QueryRow("PRAGMA user_version").Scan(&ev); err != nil {
		return 0, fmt.Errorf("%s: read its version: %w", path, err)
	}
	if err := tx.QueryRow("PRAGMA application_id").Scan(&eapp); err != nil {
		return 0, fmt.Errorf("%s: read its application ID: %w", path, err)
	}
	return checkedVersion(path, ev, uint32(eapp))
}

func checkedVersion(path string, v int, app uint32) (int, error) {
	if v < 0 {
		return 0, fmt.Errorf("%s: invalid schema version %d", path, v)
	}
	if v > 0 && app != appID {
		return 0, fmt.Errorf("%s: %w", path, ErrOldDatabase)
	}
	return v, nil
}

func (s *Store) migrate() error {
	var v, app int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if err := s.db.QueryRow(`PRAGMA application_id`).Scan(&app); err != nil {
		return err
	}
	if v > 0 && app != appID {
		return ErrOldDatabase
	}
	latest := latestVersion()
	if v > latest {
		return newerSchema(v)
	}
	if v == 0 {

		if err := s.runStep(fmt.Sprintf("PRAGMA application_id = %d;\n", appID)+baseline, baselineVersion); err != nil {
			return err
		}
		v = baselineVersion
	} else if v < oldestVersion {
		return ErrOldSchema
	}
	for ; v < latest; v++ {
		if err := s.runStep(migrations[v-oldestVersion], v+1); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) runStep(sqlText string, version int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(sqlText); err != nil {
		tx.Rollback()
		return err
	}
	if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, version)); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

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
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if h := s.txHook.Load(); h != nil {
		defer (*h)(true, time.Now())
	}
	ts := &txState{s: s, write: true}
	txStates.Store(tx, ts)
	defer txStates.Delete(tx)
	if err := fn(tx); err != nil {
		tx.Rollback()
		return endedBy(ctx, err)
	}
	version := s.changes.Add(1)
	if !ts.inboxUnchanged {
		s.inboxChanges.Store(version)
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

type Agent struct {
	ID       string    `json:"id"`
	Label    string    `json:"label"`
	Harness  string    `json:"harness"`
	Cwd      string    `json:"cwd,omitempty"`
	LastSeen time.Time `json:"last_seen"`

	LastActive time.Time `json:"last_active"`

	Listening bool `json:"listening,omitempty"`
}

const ActiveEvery = time.Minute

func touchAgent(tx *sql.Tx, a Agent, now time.Time, keepRoute bool) (Agent, error) {
	seen := ms(now)
	var active int64
	err := tx.QueryRow(`INSERT INTO agents (id, label, harness, cwd, first_seen_at, last_seen_at, last_active_at)
		VALUES (?,?,?,?,?,?,?)
		ON CONFLICT (id) DO UPDATE SET
			harness = CASE WHEN ? AND harness <> '' AND cwd <> '' THEN harness ELSE excluded.harness END,
			cwd = CASE WHEN ? AND harness <> '' AND cwd <> '' THEN cwd ELSE excluded.cwd END,
			last_seen_at = excluded.last_seen_at,
			last_active_at = CASE WHEN last_active_at < excluded.last_active_at - ? THEN excluded.last_active_at ELSE last_active_at END
		RETURNING harness, cwd, last_active_at`,
		a.ID, a.Label, a.Harness, a.Cwd, seen, seen, seen, keepRoute, keepRoute, ActiveEvery.Milliseconds()).
		Scan(&a.Harness, &a.Cwd, &active)
	if err != nil {
		return Agent{}, err
	}
	a.LastSeen, a.LastActive = fromMS(seen), fromMS(active)
	return a, nil
}

func (s *Store) MarkActive(ctx context.Context, id string, now time.Time, every time.Duration) error {
	_, err := s.db.ExecContext(ctx, `UPDATE agents SET last_active_at = ? WHERE id = ? AND last_active_at < ?`,
		ms(now), id, ms(now.Add(-every)))
	return err
}

func (s *Store) Agents(ctx context.Context) ([]Agent, error) {
	out, err := queryAllCtx(ctx, s.db, `SELECT `+agentColumns+` FROM agents ORDER BY last_seen_at DESC, id`, func(rows *sql.Rows) (Agent, error) {
		a, _, err := scanAgent(rows)
		return a, err
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		return []Agent{}, nil
	}
	return out, nil
}
