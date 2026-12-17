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

type Identity struct {
	Key *core.PrivateKey

	once    sync.Once
	cert    tls.Certificate
	certErr error
}

func (i *Identity) NodeID() string { return i.Key.NodeID() }

const identityHeader = "a2p2 identity v3"

var ErrOldHome = errors.New("this a2p2 home was made by a2p2 0.4 or earlier, whose Ed25519 key and wire " +
	"version 2 this version cannot use; nothing in it was changed. Stop any a2p2 daemon using it, move the " +
	"home aside (for example: mv ~/.a2p2 ~/.a2p2-v2) and start again: a new key is made and rooms are joined again " +
	"with new invites")

func LoadIdentity(home string) (*Identity, error) {
	path := filepath.Join(home, "identity.key")
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {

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
		if !won {
			return LoadIdentity(home)
		}
		return &Identity{Key: key}, nil
	}
	if err != nil {
		return nil, err
	}

	if err := syncDir(home); err != nil {
		return nil, fmt.Errorf("%s: making identity.key durable: %w", home, err)
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}

	if runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s is readable by other users (mode %o); run: chmod 600 %s", path, st.Mode().Perm(), path)
	}
	head, rest, _ := bytes.Cut(b, []byte("\n"))
	if string(trimSpace(head)) != identityHeader {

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

const identityTemp = ".identity.key-new-"

const identityLock = ".identity.key-lock"

var linkFile = os.Link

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
	f, err := os.CreateTemp(home, identityTemp+"*")
	if err != nil {
		return false, err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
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

	lerr := linkFile(tmp, path)
	switch {
	case lerr == nil:
	case errors.Is(lerr, os.ErrExist):
		return false, nil
	default:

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
