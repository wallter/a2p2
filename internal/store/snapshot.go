// One consistent file of the database: what a backup holds, and the copy made
// before a schema upgrade, which is the way back to the version before.

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"

	"modernc.org/sqlite"
)

// UpgradeCopyKeep is how long the copy made before an upgrade is kept. It is
// shorter than the 30 days a text lives, since the copy also keeps text
// withdrawn or expired since.
const UpgradeCopyKeep = 14 * 24 * time.Hour

var ErrNoUpgradeCopy = errors.New("a2p2 copies the database before it upgrades it and could not, so it did not upgrade: " +
	"the home is unchanged. Free space on the home's disk and run the command again, or keep using the a2p2 you had")

// Snapshot writes the database at src, as of one moment, to the new file dst,
// which only this user reads, and syncs it. It may run while a daemon writes
// src. It copies the pages as they are, so every row keeps its rowid.
func Snapshot(ctx context.Context, src, dst string) (err error) {
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	db, err := sql.Open("sqlite", fileURI(src)+"?mode=rw&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	err = conn.Raw(func(c any) error {
		source, ok := c.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("the SQLite driver cannot copy a database")
		}
		b, err := source.NewBackup(fileURI(dst))
		if err != nil {
			return err
		}
		// WHY: one step, so that no write can come between two pages.
		_, err = b.Step(-1)
		return errors.Join(err, b.Finish())
	})
	if err != nil {
		return err
	}
	return out.Sync()
}

// CheckSnapshot reports whether this build can use the database file at path:
// its schema and that SQLite reads all of it.
func CheckSnapshot(ctx context.Context, path string) error {
	v, err := checkSchemaRange(path)
	if err != nil {
		return err
	}
	if v <= 0 {
		return fmt.Errorf("%s: not an a2p2 database", path)
	}
	db, err := sql.Open("sqlite", fileURI(path)+"?mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()
	var res string
	if err := db.QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&res); err != nil {
		return err
	}
	if res != "ok" {
		return fmt.Errorf("%s is damaged: %s", path, res)
	}
	return nil
}

// UpgradeCopy is the database as it was before the last upgrade.
type UpgradeCopy struct {
	Path    string
	Version int
	Made    time.Time
}

var upgradeCopyName = regexp.MustCompile(`^before-upgrade-(\d+)\.db$`)

const upgradeCopyTemp = "before-upgrade.tmp"

// upgradeCopies lists the copies in dir, the newest first.
func upgradeCopies(dir string) (out []UpgradeCopy) {
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		m := upgradeCopyName.FindStringSubmatch(e.Name())
		info, err := e.Info()
		if m == nil || err != nil || !info.Mode().IsRegular() {
			continue
		}
		v, _ := strconv.Atoi(m[1])
		out = append(out, UpgradeCopy{Path: filepath.Join(dir, e.Name()), Version: v, Made: info.ModTime()})
	}
	slices.SortFunc(out, func(a, b UpgradeCopy) int { return b.Made.Compare(a.Made) })
	return out
}

// LatestUpgradeCopy is the copy kept in the home dir, if there is one.
func LatestUpgradeCopy(dir string) (UpgradeCopy, bool) {
	all := upgradeCopies(dir)
	if len(all) == 0 {
		return UpgradeCopy{}, false
	}
	return all[0], true
}

// DropOldUpgradeCopy removes the copies in dir made more than UpgradeCopyKeep
// before now. Call it only after a good start.
func DropOldUpgradeCopy(dir string, now time.Time) error {
	var errs []error
	for _, c := range upgradeCopies(dir) {
		if now.Sub(c.Made) > UpgradeCopyKeep {
			errs = append(errs, os.Remove(c.Path))
		}
	}
	return errors.Join(errs...)
}

type snapshotFunc func(ctx context.Context, src, dst string) error

// copyBeforeUpgrade puts a copy of the database at path, of schema v, next to
// it, and then removes the older copies.
func copyBeforeUpgrade(path string, v int, snapshot snapshotFunc) error {
	dir := filepath.Dir(path)
	tmp := filepath.Join(dir, upgradeCopyTemp)
	dst := filepath.Join(dir, fmt.Sprintf("before-upgrade-%d.db", v))
	// WHY: a start that died while copying leaves a partial file and its journal here.
	for _, p := range []string{tmp, tmp + "-journal"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%w (%v)", ErrNoUpgradeCopy, err)
		}
	}
	err := snapshot(context.Background(), path, tmp)
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err == nil {
		err = syncDir(dir)
	}
	if err != nil {
		os.Remove(tmp)
		os.Remove(tmp + "-journal")
		var size int64
		for _, p := range []string{path, path + "-wal"} {
			if st, serr := os.Stat(p); serr == nil {
				size += st.Size()
			}
		}
		return fmt.Errorf("%w (the copy needs up to %d MB: %v)", ErrNoUpgradeCopy, size>>20+1, err)
	}
	for _, c := range upgradeCopies(dir) {
		if c.Path != dst {
			_ = os.Remove(c.Path)
		}
	}
	return nil
}
