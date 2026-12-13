package store

// What attachments do on disk beside the rows: making a verified part
// live, publishing an agent's copy, the deletion queue, and what a start
// does [F10]. Rulings B3, B4 and B5 of the second review:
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
//
// This file holds the Gate and the directory walk every part uses;
// publishing, the deletion queue, what a start does and the hashing are
// in files_publish.go, files_trash.go, files_start.go and files_hash.go.

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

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
