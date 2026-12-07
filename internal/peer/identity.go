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
	"sync"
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

// identityTemp starts the name of an identity file being written.
const identityTemp = ".identity.key-new-"

// publishIdentity writes key to a private temporary file in home, syncs
// it, and links it in as path, which it never replaces: won is false if
// path appeared in the meantime. A run that stops part way leaves at most
// a temporary file, never a partial identity.key, so the next start makes
// a key as if none had been tried. Temporary files older than a minute,
// which no start still writing would leave, are removed.
func publishIdentity(home, path string, key *core.PrivateKey) (won bool, err error) {
	old, _ := filepath.Glob(filepath.Join(home, identityTemp+"*"))
	for _, o := range old {
		if st, err := os.Lstat(o); err == nil && time.Since(st.ModTime()) > time.Minute {
			_ = os.Remove(o)
		}
	}
	f, err := os.CreateTemp(home, identityTemp+"*") // mode 0600
	if err != nil {
		return false, err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // after the link, the key stays under path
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
	if err := os.Link(tmp, path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return false, nil
		}
		return false, err
	}
	syncDir(home)
	return true, nil
}

// syncDir makes a new name in dir durable, where the system allows it.
func syncDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
}

func trimSpace(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r' || b[len(b)-1] == ' ') {
		b = b[:len(b)-1]
	}
	return b
}
