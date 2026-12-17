package store

import (
	"context"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type Gate func(*Reader) (bool, error)

var ErrStale = errors.New("files: the view changed before the transaction")

var ErrRefused = errors.New("files: the bytes may no longer go live")

var ErrCopyRefused = ErrRefused

const staleTries = 8

func (s *Store) gated(ctx context.Context, prepare func() Gate, fn func(*sql.Tx) error) error {
	var err error
	for range staleTries {
		var g Gate
		if prepare != nil {
			g = prepare()
		}
		err = s.tx(ctx, func(tx *sql.Tx) error {
			if g != nil {
				ok, err := g(&Reader{tx: tx})
				if err != nil {
					return err
				}
				if !ok {
					return ErrRefused
				}
			}
			return fn(tx)
		})
		if !errors.Is(err, ErrStale) {
			return err
		}
	}
	return err
}

func (s *Store) openDir(create bool, parts ...string) (*os.Root, error) {
	cur, err := os.OpenRoot(s.root)
	if err != nil {
		return nil, err
	}
	at := s.root
	for _, name := range parts {
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
			cur.Close()
			return nil, ErrBadPath
		}
		st, err := cur.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) && create {
			if err := cur.Mkdir(name, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
				cur.Close()
				return nil, err
			}
			if err := syncDir(at); err != nil {
				cur.Close()
				return nil, err
			}
			st, err = cur.Lstat(name)
		}
		if err != nil {
			cur.Close()
			return nil, err
		}
		if st.Mode()&fs.ModeSymlink != 0 || !st.IsDir() {
			cur.Close()
			return nil, ErrBadPath
		}
		next, err := cur.OpenRoot(name)
		cur.Close()
		if err != nil {
			return nil, err
		}
		if nst, err := next.Stat("."); err != nil || !os.SameFile(nst, st) {
			next.Close()
			return nil, ErrBadPath
		}
		cur, at = next, filepath.Join(at, name)
	}
	return cur, nil
}

func (s *Store) openStoreLeaf(create bool, flags int, perm fs.FileMode, parts ...string) (*os.File, error) {
	if len(parts) < 2 {
		return nil, ErrBadPath
	}
	root, err := s.openDir(create, parts[:len(parts)-1]...)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return openLeafNoFollow(root, parts[len(parts)-1], flags, perm)
}

func (s *Store) blobVerified(room, sha string, size int64) bool {
	f, err := s.openStoreLeaf(false, os.O_RDONLY, 0, "blobs", room, sha)
	if err != nil {
		return false
	}
	defer f.Close()
	return handleHashes(f, sha, size)
}

func handleHashes(f *os.File, sha string, size int64) bool {
	ok, err := handleHash(f, sha, size)
	return ok && err == nil
}

func handleHash(f *os.File, sha string, size int64) (bool, error) {
	st, err := f.Stat()
	if err != nil {
		return false, err
	}
	if !st.Mode().IsRegular() || size >= 0 && st.Size() != size {
		return false, nil
	}
	h := sha512.New384()
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	return hex.EncodeToString(h.Sum(nil)) == sha, nil
}

func rootHash(root *os.Root, name, sha string) (bool, error) {
	f, err := openLeafNoFollow(root, name, os.O_RDONLY, 0)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err
	}
	defer f.Close()
	return handleHash(f, sha, -1)
}

var errUnverifiedBlob = &FileError{Op: "read", Code: "unverified"}

func (s *Store) unverifiedReset() {
	s.vmu.Lock()
	defer s.vmu.Unlock()
	s.unverified = map[[2]string]bool{}
}

func (s *Store) unverifiedMark(room, sha string) {
	s.vmu.Lock()
	defer s.vmu.Unlock()
	if s.unverified == nil {
		s.unverified = map[[2]string]bool{}
	}
	s.unverified[[2]string{room, sha}] = true
}

func (s *Store) unverifiedHas(room, sha string) bool {
	s.vmu.Lock()
	defer s.vmu.Unlock()
	return s.unverified[[2]string{room, sha}]
}

func (s *Store) unverifiedClear(room, sha string) {
	s.vmu.Lock()
	defer s.vmu.Unlock()
	delete(s.unverified, [2]string{room, sha})
}

var windowsReserved = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM0": true, "LPT0": true, "CONIN$": true, "CONOUT$": true, "CLOCK$": true,
	"COM¹": true, "COM²": true, "COM³": true, "LPT¹": true, "LPT²": true, "LPT³": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true}

const maxSafeName = 200

func SafeName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r == ' ' || r == '.' || r == '_' || r == '-' || r == '+' || r == '(' || r == ')',
			r >= '0' && r <= '9', isLetter(r):
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	cut := func(s string) string {
		for len(s) > maxSafeName {
			_, size := lastRune(s)
			s = strings.TrimRight(s[:len(s)-size], ". ")
		}
		return s
	}
	out := cut(strings.Trim(b.String(), ". "))
	if out == "" {
		out = "file"
	}
	stem := strings.ToUpper(strings.SplitN(out, ".", 2)[0])
	if windowsReserved[strings.TrimRight(stem, " ")] {
		out = cut("_" + out)
	}
	return out
}

func numbered(name string, i int) string {
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if stem == "" {
		stem, ext = name, ""
	}
	return fmt.Sprintf("%s (%d)%s", stem, i, ext)
}
