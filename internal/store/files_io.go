package store

// Attachment disk primitives: gated transactions, safe directory walking,
// SHA-384 verification of blobs and unverified tracking, and SafeName [F10].
// Rulings B3, B4 and B5 of the second review:
//
//   - Validate first, then move bytes: the gate (the caller's rule, asked
//     inside the transaction) decides before a part is renamed into place
//     or a copy's name is linked, and the rows that make them live commit
//     in that same transaction.
//   - Deletion removes only what a2p2 can prove it installed: a copy by the
//     file identity recorded when it was linked (device and inode, or the
//     Windows volume and file index), never a file that only has the same
//     name, size or bytes. Every directory on the way is opened one
//     component at a time from the home, refusing a link. A lookup that
//     fails keeps the entry; it leaves the queue only when the path is gone
//     and its directory synced, and the queue also runs on a timer.
//   - No part outlives a restart: a start drops every part, so a download
//     or upload cut by a crash starts again from zero. Where a directory
//     cannot be synced (Windows) a start also reconciles rows against files
//     in both directions, and a removal stays queued until a later start
//     sees the path gone.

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

// ---- gated transactions and safe directory walks ----

// A Gate is a caller's rule asked inside the transaction that makes bytes
// live: true lets them go live in it. A Gate returning ErrStale is asked
// again in a new transaction (prepare reads what it needs outside one).
type Gate func(*Reader) (bool, error)

// ErrStale: what a gate was prepared against changed before its
// transaction began; it is prepared and asked again.
var ErrStale = errors.New("files: the view changed before the transaction")

// ErrRefused: a gate said no; nothing went live.
var ErrRefused = errors.New("files: the bytes may no longer go live")

// ErrCopyRefused is ErrRefused for an agent's copy.
var ErrCopyRefused = ErrRefused

// staleTries bounds how often a gate is prepared again.
const staleTries = 8

// gated runs fn in one transaction after prepare()'s gate said yes in it.
// A nil prepare asks nothing.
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

// openDir opens the directory home/parts[0]/parts[1]/... one component at
// a time, refusing a link or anything but a directory at each (ErrBadPath)
// and checking that what was opened is what was looked at. With create it
// makes what is missing, synced into its parent [B4].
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
			return nil, ErrBadPath // swapped for a link between the look and the open
		}
		cur, at = next, filepath.Join(at, name)
	}
	return cur, nil
}

// ---- hashing and unverified blob tracking ----

// blobVerified reports whether path is a regular file (its last element
// not followed) of size bytes (size < 0: any) whose SHA-384 is sha.
func blobVerified(path, sha string, size int64) bool {
	f, err := os.OpenFile(path, os.O_RDONLY|oNoFollow, 0)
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

// handleHash is handleHashes telling a file that does not match (false,
// nil) from one that could not be read (err).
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

// rootHash is handleHash for name inside root; a name that is not there
// does not match.
func rootHash(root *os.Root, name, sha string) (bool, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|oNoFollow, 0)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err
	}
	defer f.Close()
	return handleHash(f, sha, -1)
}

// errUnverifiedBlob: a held blob the last start could not examine did not
// hash to its name when it was first opened; it is not served [W1].
var errUnverifiedBlob = &FileError{Op: "read", Code: "unverified"}

// The blobs the last start could not examine (W1), under vmu, a leaf.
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

// ---- safe manifest filenames ----

// windowsReserved are names Windows will not create, with any extension.
var windowsReserved = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM0": true, "LPT0": true, "CONIN$": true, "CONOUT$": true, "CLOCK$": true,
	"COM¹": true, "COM²": true, "COM³": true, "LPT¹": true, "LPT²": true, "LPT³": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true}

// maxSafeName is the most bytes of a name SafeName makes (PROTOCOL 10.8).
const maxSafeName = 200

// SafeName is a manifest name made safe as one path element (PROTOCOL
// 10.8): every character other than a letter, a digit, a space or ._-+()
// becomes _ ; no leading or trailing dots or spaces; a Windows reserved
// name is prefixed with _ ; at most 200 bytes; never empty, "." or "..".
// Unicode is not normalised (that would need a dependency): a combining
// mark is not a letter, so it becomes _.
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
