package store

// Hashing the files a start examines, and the blobs it could not
// examine.

import (
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
)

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
