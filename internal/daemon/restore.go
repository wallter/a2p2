// Restore of a backup into an empty home. A restored home needs nothing more to
// write safely: every start of a daemon begins a new stream for its records and
// signs no room change before it has caught up with another member.

package daemon

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/wallter/a2p2/internal/peer"
	"github.com/wallter/a2p2/internal/store"
)

const restorePrefix = ".restore-"

// Restore fills the empty home from the backup file src and returns the id of
// the machine it now is. A backup of an older schema is upgraded, as usual, at
// the first start.
func Restore(ctx context.Context, home, src string) (node string, err error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	if err := PrepareHome(home); err != nil {
		return "", err
	}
	lock, err := openLock(home)
	if lockHeld(err) {
		return "", fmt.Errorf("a daemon runs in %s: run a2p2 stop (and stop its service) first", home)
	} else if err != nil {
		return "", err
	}
	defer releaseLock(lock)
	if err := undoRestore(home); err != nil {
		return "", err
	}
	// WHY: a journal or log left beside a restored database would be applied to it.
	for _, name := range []string{databaseFile, databaseFile + "-wal", databaseFile + "-journal", identityFile, configFile, blobsDir} {
		if _, err := os.Lstat(filepath.Join(home, name)); !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("%s already holds an a2p2 home (%s is there), and a backup is restored only into an empty one. "+
				"Run a2p2 stop, move the home aside (mv %s %s-old) and restore again", home, name, home, home)
		}
	}
	// WHY: all is unpacked and checked beside the home's files first, so that a bad
	// backup or a crash leaves the home empty.
	stage, err := os.MkdirTemp(home, restorePrefix+"*")
	if err != nil {
		return "", err
	}
	moving := false
	defer func() {
		// Once files move in, the folder stays until all have: it tells a
		// retry that they are an unfinished restore's.
		if !moving || err == nil {
			os.RemoveAll(stage)
		}
	}()
	if err := unpack(ctx, in, stage); err != nil {
		return "", fmt.Errorf("%s is not a whole a2p2 backup: %w", src, err)
	}
	for _, name := range []string{databaseFile, identityFile} {
		if _, err := os.Stat(filepath.Join(stage, name)); err != nil {
			return "", fmt.Errorf("%s is not a whole a2p2 backup: it holds no %s", src, name)
		}
	}
	if err := store.CheckSnapshot(ctx, filepath.Join(stage, databaseFile)); err != nil {
		return "", err
	}
	id, err := peer.LoadIdentity(stage)
	if err != nil {
		return "", err
	}
	// The key goes last: a home without it starts no daemon that could write.
	moving = true
	for _, name := range []string{blobsDir, configFile, databaseFile, identityFile} {
		if err := os.Rename(filepath.Join(stage, name), filepath.Join(home, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	return id.NodeID(), syncPath(home)
}

// undoRestore empties a home that a restore left half filled: its folder is
// still there and the key, which moves last, is not.
func undoRestore(home string) error {
	stages, _ := filepath.Glob(filepath.Join(home, restorePrefix+"*"))
	if len(stages) == 0 {
		return nil
	}
	if _, err := os.Lstat(filepath.Join(home, identityFile)); errors.Is(err, fs.ErrNotExist) {
		for _, name := range []string{databaseFile, configFile, blobsDir} {
			if err := os.RemoveAll(filepath.Join(home, name)); err != nil {
				return err
			}
		}
	}
	for _, p := range stages {
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	return nil
}

// unpack writes the files of a backup under dir and takes no other name.
func unpack(ctx context.Context, r io.Reader, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	tr := tar.NewReader(r)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		name := h.Name
		known := name == databaseFile || name == identityFile || name == configFile || strings.HasPrefix(name, blobsDir+"/")
		if h.Typeflag != tar.TypeReg || !known || path.Clean(name) != name || !filepath.IsLocal(name) {
			return fmt.Errorf("unexpected entry %q", name)
		}
		if err := root.MkdirAll(path.Dir(name), 0o700); err != nil {
			return err
		}
		f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, tr)
		if err == nil {
			err = f.Sync()
		}
		if err := errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
}
