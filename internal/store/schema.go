// Which database versions this build opens, how it reads the version without
// changing the file, and how it brings an older one up.

package store

import (
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
)

const oldestVersion = 27

var migrations = []string{
	levelsStep,
	positionsStep,
	grantsStep,
	clockStep,
}

// levelsStep brings a home of version 27 to 28. An agent registered before
// D165 has no default level and follows a held room without a row at `all`,
// but gets `addressed` in each room that comes later: both become its rows.
// Then only the exceptions from an agent's default stay. An activity time
// equal to a registration's was never a call (versions before v0.19.0). Who
// wrote in a room, asked for every status and inbox, gets an index.
const levelsStep = `
INSERT INTO levels (agent, room, level)
  SELECT r.agent, o.id, 'all' FROM registrations r, rooms o
  WHERE o.left_at = 0 AND lower(r.agent) <> 'human'
    AND NOT EXISTS (SELECT 1 FROM levels l WHERE l.agent = r.agent AND l.room IN ('', o.id));
INSERT INTO levels (agent, room, level)
  SELECT agent, '', 'addressed' FROM registrations
  WHERE lower(agent) <> 'human' AND agent NOT IN (SELECT agent FROM levels WHERE room = '');
DELETE FROM levels WHERE room <> ''
  AND level = (SELECT d.level FROM levels d WHERE d.agent = levels.agent AND d.room = '');
UPDATE agents SET last_active_at = 0 WHERE last_active_at = last_seen_at;
DROP TABLE meta;
DROP TABLE relays;
DROP TABLE relay_marks;
DROP INDEX log_position;
DROP INDEX log_arrival_position;
DROP INDEX room_invites_room;
ALTER TABLE room_invites DROP COLUMN name;
ALTER TABLE room_invites DROP COLUMN addrs;
ALTER TABLE room_invites DROP COLUMN reason;
ALTER TABLE joins DROP COLUMN updated_at;
ALTER TABLE room_files DROP COLUMN decided_at;
ALTER TABLE shown ADD COLUMN how INTEGER NOT NULL DEFAULT 0;
ALTER TABLE shown ADD COLUMN printed_by TEXT NOT NULL DEFAULT '';
CREATE TABLE sessions (session TEXT PRIMARY KEY, label TEXT NOT NULL, named INTEGER NOT NULL, used_at INTEGER NOT NULL);
CREATE INDEX records_writers ON records (room, agent, author, created) WHERE kind = 'message';
`

const appID = 0x61327033

var ErrOldDatabase = errors.New("this a2p2 database was made by a2p2 0.4 or earlier, whose Ed25519 key and wire " +
	"version 2 this version cannot use; neither it nor its write-ahead log was changed. Stop any a2p2 daemon using it, move the " +
	"home aside (for example: mv ~/.a2p2 ~/.a2p2-v2) and start again: rooms are joined again with new invites")

var ErrOldSchema = fmt.Errorf("this home's database is older than schema %d, the oldest this a2p2 opens. It was not changed. "+
	"For schema 24 to 26: install a2p2 v0.19.0, run a2p2 status once and then a2p2 stop, and install this version again. "+
	"For an older schema: keep the a2p2 that made it, or stop a2p2 and move the home aside to start fresh "+
	"(for example: mv ~/.a2p2 ~/.a2p2-old)", oldestVersion)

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

// checkSchemaRange returns the schema of the database at path, 0 if there is
// none yet, and refuses one this build cannot use.
func checkSchemaRange(path string) (int, error) {
	v, err := readSchema(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if v > latestVersion() {
		return 0, newerSchema(v)
	}
	if v > 0 && v < oldestVersion {
		return 0, fmt.Errorf("%s (schema %d): %w", path, v, ErrOldSchema)
	}
	return v, nil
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
	if v == latest {
		return nil
	}
	// WHY: all steps in one transaction, so that a crash never leaves a schema between
	// two releases, whose copy would take the place of the one from before the upgrade.
	return s.runStep(strings.Join(migrations[v-oldestVersion:], ""), latest)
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
