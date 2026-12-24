// Backup of a home: one tar file of what cannot be fetched again, made while
// the daemon runs: the database, config.json, the stored file bytes and the
// identity key. Partial downloads, the copies given to agents and all that
// belongs to one computer (install records, log, socket) are left out.

package daemon

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

const (
	configFile   = "config.json"
	identityFile = "identity.key"
	databaseFile = "a2p2.db"
	blobsDir     = "blobs"
)

// snapshotPrefix names the database snapshot a backup keeps in the home while
// it writes; one older than snapshotStale was left by a backup that died.
const (
	snapshotPrefix = ".backup-db-"
	snapshotStale  = time.Hour
)

// Backup writes the home to the new file dst, which only this user reads, and
// returns its size. It never replaces a file.
func Backup(ctx context.Context, home, dst string) (size int64, err error) {
	if err := CheckHome(home); err != nil {
		return 0, err
	}
	for _, name := range []string{databaseFile, identityFile} {
		if _, err := os.Stat(filepath.Join(home, name)); err != nil {
			return 0, fmt.Errorf("nothing to back up in %s: %w", home, err)
		}
	}
	held, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return 0, fmt.Errorf("%s exists, and a2p2 does not overwrite a backup: name another file", dst)
	} else if err != nil {
		return 0, err
	}
	held.Close()
	defer func() {
		if err != nil {
			os.Remove(dst)
		}
	}()

	db, err := snapshotHome(ctx, home)
	if err != nil {
		return 0, fmt.Errorf("copy the database: %w", err)
	}
	defer os.RemoveAll(filepath.Dir(db))
	out, err := os.CreateTemp(filepath.Dir(dst), ".a2p2-backup-*")
	if err != nil {
		return 0, err
	}
	defer os.Remove(out.Name())
	defer out.Close()
	if err := writeArchive(ctx, out, home, db); err != nil {
		return 0, err
	}
	if err := out.Sync(); err != nil {
		return 0, err
	}
	st, err := out.Stat()
	if err != nil {
		return 0, err
	}
	if err := out.Close(); err != nil {
		return 0, err
	}
	if err := os.Rename(out.Name(), dst); err != nil {
		return 0, err
	}
	return st.Size(), syncPath(filepath.Dir(dst))
}

// snapshotHome returns a snapshot of the home's database in a folder of its own.
func snapshotHome(ctx context.Context, home string) (string, error) {
	old, _ := filepath.Glob(filepath.Join(home, snapshotPrefix+"*"))
	for _, p := range old {
		if st, err := os.Stat(p); err == nil && time.Since(st.ModTime()) > snapshotStale {
			os.RemoveAll(p)
		}
	}
	dir, err := os.MkdirTemp(home, snapshotPrefix+"*")
	if err != nil {
		return "", err
	}
	db := filepath.Join(dir, databaseFile)
	if err := store.Snapshot(ctx, databasePath(home), db); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return db, nil
}

// writeArchive puts the identity key last: a file cut short then has none, and
// a restore refuses it.
func writeArchive(ctx context.Context, w io.Writer, home, db string) error {
	tw := tar.NewWriter(w)
	add := func(name, path string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return err
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: st.Size(), ModTime: st.ModTime()}); err != nil {
			return err
		}
		_, err = io.CopyN(tw, f, st.Size())
		return err
	}
	if err := add(databaseFile, db); err != nil {
		return err
	}
	if err := add(configFile, filepath.Join(home, configFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// WHY: the bytes are read after the database: a file it names is then still there unless
	// its text has gone since, and then the restored daemon drops it as well.
	err := filepath.WalkDir(filepath.Join(home, blobsDir), func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
		rel, err := filepath.Rel(home, path)
		if err != nil {
			return err
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if d.IsDir() && len(parts) == 3 && parts[2] == "part" {
			return filepath.SkipDir
		}
		if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".a2p2-") {
			return nil
		}
		if err := add(filepath.ToSlash(rel), path); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := add(identityFile, filepath.Join(home, identityFile)); err != nil {
		return err
	}
	return tw.Close()
}

// syncPath makes a rename into dir durable; Windows cannot sync a folder.
func syncPath(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
