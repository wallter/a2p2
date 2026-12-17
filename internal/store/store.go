// Package store is the machine's durable state in one SQLite file: signed
// records and streams, the room log and its member cache, requests,
// invites and joins, what peers hold, their addresses, agents and each
// agent's reading.
//
// Every exported method is one transaction. A method that returns nil has
// committed; that is the property the delivery guarantees are built on.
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

// ErrNotFound is returned when a referenced row does not exist.
var ErrNotFound = errors.New("not found")

// oldestVersion is the oldest schema version a2p2 opens: a home below it
// is refused (ErrOldSchema). The baseline makes a fresh home at
// baselineVersion; the steps below bring a home of a version from here up
// to the version the last step ends at (D110).
const oldestVersion = 24

// migrations holds the steps a2p2 still runs: migrations[i] upgrades a
// home from version oldestVersion+i to oldestVersion+i+1. Append only.
var migrations = []string{
	dropDeadStep, // 24
	headsStep,    // 25
}

// Store wraps the database. Safe for concurrent use.
type Store struct {
	db *sql.DB
	// registerWindow overrides RegisterWindow in unit tests when positive.
	registerWindow int
	// Prepare the two inbox checks once per store. Tx.Stmt runs them
	// against the current snapshot. No result survives a transaction.
	caughtUp, sendDecisions *sql.Stmt
	// changes counts write transactions, raised inside each one just
	// before its commit. With one connection, a read that starts after
	// changes was read sees every write counted by then (see Changes).
	changes        atomic.Int64
	inboxChanges   atomic.Int64
	noPendingJoins atomic.Int64 // Changes + 1 at the last empty accepted-join scan
	// Only a write confined to one mailbox may skip the shared version.
	// A fixed table bounds memory across short-lived registrations.
	inboxShared atomic.Int64
	inboxLabels [4096]atomic.Int64
	// root is the directory under which attachments live (files.go):
	// the database's own directory. fileMu serialises putting bytes at a
	// path with the deletion queue's run.
	//
	// Lock order [K4]. A lock may be taken while holding only those
	// before it: node.Rooms.mu, then node.Machine.mu (a write), then
	// fileMu or stageMu (never both), then a database transaction, then
	// the leaves, each taken alone and never held while waiting for
	// anything (node.Rooms.smu and fmu, node.Files.mu, resMu). So under
	// fileMu nothing
	// waits for Rooms.mu: a gate's prepare reads Rooms.State, which takes
	// only smu; and a deletion run from under Rooms.mu (a leave) may wait
	// for fileMu, since no holder of fileMu waits for Rooms.mu.
	// texts.mu (the summary cache, summary.go) is a leaf too, taken inside
	// a transaction; a transaction that wrote records holds it across its
	// commit, which waits for nothing but the disk.
	// INVARIANT [K4]: Lock order: Rooms.mu -> Machine.mu -> fileMu|stageMu (never both) -> DB tx -> leaf locks (smu, fmu, Files.mu, resMu, texts.mu; never wait while held).
	root   string
	fileMu sync.Mutex
	// unknownFiles counts what the last start left under blobs/ because
	// a2p2 does not generate its name [K3].
	unknownFiles atomic.Int64
	unknownBytes atomic.Int64
	// unverified, under vmu (a leaf), names the held blobs the last start
	// could not examine: OpenBlob hashes one before serving it [W1].
	vmu        sync.Mutex
	unverified map[[2]string]bool
	// stageMu serialises staging reservations; resMu guards staging, the
	// bytes reserved by requests being staged (finding 9).
	stageMu, resMu            sync.Mutex
	staging                   map[string]stageRes
	roomBudget, machineBudget int64
	// texts is, per room, its records without live text as of the last
	// commit, for Reader.Summary (summary.go). Its lock is a leaf, held
	// across the commit of a transaction that wrote records.
	texts textCache
}

// Changes is the number of write transactions begun committing. Read it
// before a read transaction: if it is the same later, nothing that read
// saw has changed since (a raise for a commit that failed only makes the
// caller look again).
func (s *Store) Changes() int64 { return s.changes.Load() }

// InboxChanges is the last Changes value that could affect an inbox.
// Profile refreshes and duplicate receipts leave it alone. Sample it
// before the read, as for Changes. It says nothing about clock expiry.
func (s *Store) InboxChanges() int64 { return s.inboxChanges.Load() }

// InboxVersion is the last Changes value that may affect label's inbox.
// Sample before reading, as for InboxChanges. The single SQLite writer
// publishes increasing versions before commit, so neither source can
// hide a later write from the other.
func (s *Store) InboxVersion(label string) int64 {
	return max(s.inboxShared.Load(), s.inboxSlot(label).Load())
}

// A collision only makes both labels check again. No IDs or mail are
// stored here, and this index never decides which messages to show.
func (s *Store) inboxSlot(label string) *atomic.Int64 {
	return &s.inboxLabels[crc32.ChecksumIEEE([]byte(label))%uint32(len(s.inboxLabels))]
}

// Open opens (creating and migrating if needed) the database at path.
func Open(path string) (*Store, error) {
	return openWith(path, "FULL")
}

// OpenTest opens a test database with synchronous=OFF while keeping WAL,
// foreign_keys=1, and secure_delete=1 enabled. Durability/crash tests must
// call Open directly.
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
		// Dropped text (withdrawn, expired, voided) is overwritten in the
		// database file, not only unlinked; see Scrub for the log file.
		"&_pragma=secure_delete(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One connection: every transaction is serialised, which is what makes
	// assigning positions and arrival order trivially race-free.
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

// FileURI is fileURI, for tests and benchmarks that open a database file
// of their own: append "?" and parameters to it.
func FileURI(path string) string { return fileURI(path) }

// fileURI is path as an SQLite URI filename (sqlite.org/uri.html), with
// every byte but letters, digits, "-._~", '/' and ':' percent-escaped, so
// that SQLite opens exactly path ('?', '#' and '%' have a meaning in a
// URI) and the driver reads only our parameters. An absolute path takes
// an empty authority, file:///dir/file, and on Windows the documented
// form file:///C:/dir/file; a relative one stays relative, file:dir/file.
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

// misplacedPath is where a2p2 0.2.3 and earlier opened path, which they
// gave SQLite unescaped, as SQLite's URI parser read it: cut at the first
// '?' or '#', each %XX decoded, and cut at a %00 (SQLite ignores the rest
// of the path there). ok is false if that is path itself.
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

// checkMisplaced refuses to create a new database at path when there is
// none yet and an a2p2 database is where an older a2p2 opened path
// (misplacedPath): opening would start an empty node beside it. Anything
// else there (no file, a directory, another program's file or SQLite
// database) does not stop the open.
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

// isA2P2Database reports whether the file at path (a link is followed, as
// SQLite did) is an SQLite database with this store's marks: a schema
// version it sets, and its tables meta, rooms and agents. It opens it
// read-only and changes nothing in it.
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
	s.noPendingJoins.Store(-1) // disable the shortcut even if an earlier scan is finishing
	return s.db.Close()
}

// Scrub moves everything in the write-ahead log into the database file and
// truncates the log, so that text dropped since the last scrub (withdrawn,
// expired, voided) is no longer in any file of the store. It is not a
// forensic guarantee: blocks the operating system has freed are its own.
// The daemon calls it every minute and it is cheap when little was written.
func (s *Store) Scrub(ctx context.Context) error {
	// The pragma answers busy=1 in its row, not with an error, when a
	// reader holding an older snapshot kept it from truncating the log.
	var busy, logFrames, moved int
	if err := s.db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &moved); err != nil {
		return err
	}
	if busy != 0 {
		return ErrScrubIncomplete
	}
	return nil
}

// ErrScrubIncomplete is Scrub's answer when SQLite could not truncate the
// write-ahead log because it was busy (a reader held it); a later Scrub
// tries again.
var ErrScrubIncomplete = errors.New("store: SQLite could not truncate the write-ahead log because it was busy")

// appID is stored in the database header (PRAGMA application_id) by every
// database made by wire version 3, "a2p3" in ASCII. A database with a
// schema version and no appID was made by a2p2 0.4 or earlier.
const appID = 0x61327033

// ErrOldDatabase is Open's refusal of a database made by a2p2 0.4 or
// earlier: its signed log holds Ed25519 signatures and SHA-384 ids that
// wire version 3 cannot check or continue. The database and its
// write-ahead log are left unchanged.
var ErrOldDatabase = errors.New("this a2p2 database was made by a2p2 0.4 or earlier, whose Ed25519 key and wire " +
	"version 2 this version cannot use; neither it nor its write-ahead log was changed. Stop any a2p2 daemon using it, move the " +
	"home aside (for example: mv ~/.a2p2 ~/.a2p2-v2) and start again: rooms are joined again with new invites")

// ErrOldSchema is Open's refusal of a database whose schema version is
// above 0 and below oldestVersion: this a2p2 cannot open a home that old.
// It is not changed.
var ErrOldSchema = fmt.Errorf("this database needs an older a2p2. This build requires schema %d or later. "+
	"The database is unchanged. Keep using the previous binary with this home, or stop a2p2 and move the home aside to start fresh", oldestVersion)

// ErrNewSchema refuses a home beyond the last migration this binary knows.
var ErrNewSchema = errors.New("the database schema is newer than this build supports. Upgrade a2p2 before using this home")

func newerSchema(v int) error {
	return fmt.Errorf("database is version %d, this binary understands %d: %w", v, latestVersion(), ErrNewSchema)
}

// SchemaReport compares a home's committed schema with this binary (D130).
type SchemaReport struct {
	Version int    `json:"version"`
	Oldest  int    `json:"oldest"`
	Latest  int    `json:"latest"`
	Status  string `json:"status"`
}

func latestVersion() int { return oldestVersion + len(migrations) }

// InspectSchema reads metadata only. It never creates or migrates a database.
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

// readSchema runs before Open switches the database to WAL mode.
// An empty or uninitialized file still goes through normal initialization.
// SQLite may rebuild its derived shared-memory index when reading a log.
func readSchema(path string) (int, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, fmt.Errorf("%s: expected a regular database file", path)
	}
	// Check before reading the header. A checkpoint may replace the
	// header and remove the WAL between these two reads.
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
	// A read-only SQLite connection can create an empty WAL. Without a
	// log, the checkpointed WAL-mode header is already definitive.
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
	// Keep both fields on one SQLite snapshot, even during a migration.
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
		// the header is a2p2's in the transaction that makes the home, so a
		// failed open leaves another program's file as it was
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

// runStep runs one schema step and raises user_version to version, in one
// transaction.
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

// Check runs SQLite's integrity check (used by doctor).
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
	if h := txHook; h != nil {
		defer h(true, time.Now())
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
	// The notes reach the cache before any read can see what they say:
	// a read asks the cache under its lock, held from before the commit.
	s.texts.mu.Lock()
	defer s.texts.mu.Unlock()
	if err := tx.Commit(); err != nil {
		s.texts.dropped() // committed or not: read again
		return endedBy(ctx, err)
	}
	s.texts.committed(ts)
	return nil
}

// endedBy is err, or ctx's own error where err only says that the
// transaction was rolled back because ctx ended.
func endedBy(ctx context.Context, err error) error {
	if errors.Is(err, sql.ErrTxDone) && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// txHook, when set, is told of every transaction once it ends: whether it
// could write, and when it began (it holds the one connection from then).
// Only the benchmark build sets it (bench_hooks.go).
var txHook func(write bool, began time.Time)

func ms(t time.Time) int64     { return t.UnixMilli() }
func fromMS(v int64) time.Time { return time.UnixMilli(v).UTC() }
func jsonText(v any) string    { b, _ := json.Marshal(v); return string(b) }

// Agent is a local participant: a harness session, a script, or the human.
type Agent struct {
	ID       string    `json:"id"`
	Label    string    `json:"label"`
	Harness  string    `json:"harness"`
	Cwd      string    `json:"cwd,omitempty"`
	LastSeen time.Time `json:"last_seen"`
	// LastActive is when a call last named this agent (D77): a tool or a
	// CLI call made as it. Zero when none was recorded.
	LastActive time.Time `json:"last_active"`
	// Listening: an inbox wait is open for the agent now. Never stored:
	// the daemon sets it when it serves the list (D117).
	Listening bool `json:"listening,omitempty"`
}

// ActiveEvery is how stale an agent's last-active time may be before a
// registration or a call that names it writes a new one (D77).
const ActiveEvery = time.Minute

// touchAgent registers an agent or refreshes its last-seen time. If
// keepRoute is set, preserve an existing harness and directory together.
// Decide this inside the upsert so a concurrent registration cannot be
// lost between a lookup and the write. Return the effective route and
// last-active time, which moves forward at most once per ActiveEvery.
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

// MarkActive records that a call named the agent id (D77), only when the
// stored time is older than every, so a burst of calls is one write. An
// unknown id changes nothing.
func (s *Store) MarkActive(ctx context.Context, id string, now time.Time, every time.Duration) error {
	_, err := s.db.ExecContext(ctx, `UPDATE agents SET last_active_at = ? WHERE id = ? AND last_active_at < ?`,
		ms(now), id, ms(now.Add(-every)))
	return err
}

// Agents lists local agents, most recently seen first.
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
