// Package peer is the node-to-node layer: the node's key, and mutual-TLS
// HTTP between nodes. Nothing here decides what a peer may do; it only proves
// which node is on the other end and hands the request to internal/node.
package peer

import (
	"bytes"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// Identity is a node's long-lived composite key: ML-DSA-87 and ECDSA
// P-384 (PROTOCOL section 0). The node id is the hash of both public keys.
type Identity struct {
	Key *core.PrivateKey

	once    sync.Once // linkCert
	cert    tls.Certificate
	certErr error
}

// NodeID is the node id: 64 lowercase hex.
func (i *Identity) NodeID() string { return i.Key.NodeID() }

// identityHeader is the first line of a version 3 identity file; the second
// is the hex of core.PrivateKey.Bytes (160 characters).
const identityHeader = "a2p2 identity v3"

// ErrOldHome is LoadIdentity's refusal of a home made by a2p2 0.4 or
// earlier: an Ed25519 key, which version 3 cannot use.
var ErrOldHome = errors.New("this a2p2 home was made by a2p2 0.4 or earlier, whose Ed25519 key and wire " +
	"version 2 this version cannot use; nothing in it was changed. Stop any a2p2 daemon using it, move the " +
	"home aside (for example: mv ~/.a2p2 ~/.a2p2-v2) and start again: a new key is made and rooms are joined again " +
	"with new invites")

// LoadIdentity reads home/identity.key, creating it on first use. The file
// must be readable only by its owner. A home made by a2p2 0.4 or earlier
// (an Ed25519 seed in identity.key, or a database without a key) is refused
// with ErrOldHome and left as it is.
func LoadIdentity(home string) (*Identity, error) {
	path := filepath.Join(home, "identity.key")
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		// A database with no key: an earlier home whose key was lost or
		// moved, whose signed log no new key could continue.
		if _, err := os.Stat(filepath.Join(home, "a2p2.db")); err == nil {
			return nil, fmt.Errorf("%s: %w", home, ErrOldHome)
		}
		key, err := core.GenerateKey()
		if err != nil {
			return nil, err
		}
		won, err := publishIdentity(home, path, key)
		if err != nil {
			return nil, err
		}
		if !won { // another process made one first: use that one
			return LoadIdentity(home)
		}
		return &Identity{Key: key}, nil
	}
	if err != nil {
		return nil, err
	}
	// The name may come from a start that published it and then failed to
	// make the directory durable: make it so before anything depends on it.
	if err := syncDir(home); err != nil {
		return nil, fmt.Errorf("%s: making identity.key durable: %w", home, err)
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	// Windows has no file modes (Go reports 0666); the key is guarded by
	// the home's access control list, which the daemon checks.
	if runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s is readable by other users (mode %o); run: chmod 600 %s", path, st.Mode().Perm(), path)
	}
	head, rest, _ := bytes.Cut(b, []byte("\n"))
	if string(trimSpace(head)) != identityHeader {
		// 0.4 and earlier wrote one line: the 32-byte Ed25519 seed in hex.
		if seed, err := hex.DecodeString(string(trimSpace(head))); err == nil && len(seed) == 32 && len(trimSpace(rest)) == 0 {
			return nil, fmt.Errorf("%s: %w", home, ErrOldHome)
		}
		return nil, fmt.Errorf("%s is not a valid a2p2 key", path)
	}
	raw, err := hex.DecodeString(string(trimSpace(rest)))
	if err != nil {
		return nil, fmt.Errorf("%s is not a valid a2p2 key", path)
	}
	key, err := core.NewPrivateKey(raw)
	clear(raw)
	if err != nil {
		return nil, fmt.Errorf("%s is not a valid a2p2 key", path)
	}
	return &Identity{Key: key}, nil
}

// identityTemp starts the name of an identity file being written;
// os.CreateTemp adds digits.
const identityTemp = ".identity.key-new-"

// identityLock is the file locked (flock, LockFileEx) while an identity
// is published by rename, where the file system has no hard links. It
// stays in the home once made.
const identityLock = ".identity.key-lock"

// linkFile is os.Link; tests replace it to play a file system without
// hard links.
var linkFile = os.Link

// isIdentityTemp says whether name is one os.CreateTemp made from
// identityTemp: the prefix, then digits only.
func isIdentityTemp(name string) bool {
	rest, ok := strings.CutPrefix(name, identityTemp)
	if !ok || rest == "" {
		return false
	}
	for _, c := range rest {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// publishIdentity writes key to a private temporary file in home, syncs
// it, and publishes it as path, which it never replaces: won is false if
// path appeared in the meantime. A run that stops part way leaves at most
// a temporary file, never a partial identity.key, so the next start makes
// a key as if none had been tried. Temporary files older than a minute,
// which no start still writing would leave, are removed: regular files
// of the exact temporary name only.
func publishIdentity(home, path string, key *core.PrivateKey) (won bool, err error) {
	if ents, err := os.ReadDir(home); err == nil {
		for _, e := range ents {
			if !e.Type().IsRegular() || !isIdentityTemp(e.Name()) {
				continue
			}
			if st, err := e.Info(); err == nil && time.Since(st.ModTime()) > time.Minute {
				_ = os.Remove(filepath.Join(home, e.Name()))
			}
		}
	}
	f, err := os.CreateTemp(home, identityTemp+"*") // mode 0600
	if err != nil {
		return false, err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // after a link, the key stays under path; after a rename, tmp is gone
	raw := key.Bytes()
	text := []byte(identityHeader + "\n" + hex.EncodeToString(raw) + "\n")
	clear(raw)
	_, err = f.Write(text)
	clear(text)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return false, err
	}
	// A hard link publishes the whole file at once and, unlike a rename,
	// fails rather than replace an identity that appeared meanwhile.
	lerr := linkFile(tmp, path)
	switch {
	case lerr == nil:
	case errors.Is(lerr, os.ErrExist):
		return false, nil
	default:
		// No hard links here (or another failure of the link alone):
		// rename in the same directory, under a lock every creator takes,
		// after checking that no identity appeared.
		won, err := renameIdentity(home, tmp, path)
		if err != nil || !won {
			return won, err
		}
	}
	if err := syncDir(home); err != nil {
		return false, fmt.Errorf("%s: making identity.key durable: %w", home, err)
	}
	return true, nil
}

// renameIdentity publishes tmp as path by rename, if path does not exist,
// holding an exclusive lock on identityLock around the check and the
// rename. The lock file stays in place and is never removed (removing it
// would let two starts lock two different files); the system drops the
// lock when its holder closes the file or stops, so a crashed start
// leaves nothing to take over. A lock file left by an earlier version is
// just locked again.
func renameIdentity(home, tmp, path string) (won bool, err error) {
	lock := filepath.Join(home, identityLock)
	l, err := os.OpenFile(lock, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return false, err
	}
	defer l.Close()
	deadline := time.Now().Add(10 * time.Second)
	for {
		err := tryLockFile(l)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			return false, fmt.Errorf("%s is held by another start: %w", lock, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer unlockFile(l)
	if _, err := os.Lstat(path); err == nil {
		return false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return false, err
	}
	return true, nil
}

// syncDir makes a new name in dir durable. It reports a failure where the
// system supports syncing a directory; Windows does not, and some file
// systems answer that they cannot (EINVAL, ENOTSUP), which is no failure.
// A variable so that tests can make it fail.
var syncDir = func(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	if err := d.Sync(); err != nil && !errors.Is(err, syscall.EINVAL) && !errors.Is(err, syscall.ENOTSUP) {
		return err
	}
	return nil
}

func trimSpace(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r' || b[len(b)-1] == ' ') {
		b = b[:len(b)-1]
	}
	return b
}
