package peer

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// A start that stopped while writing its new key (out of disk space, a
// crash) leaves only a temporary file: the next start makes a key and
// uses it, and the stale temporary file goes.
//
// Requirements: D1
func TestAPartialIdentityFileDoesNotBlockTheNextStart(t *testing.T) {
	dir := t.TempDir()
	partial := filepath.Join(dir, identityTemp+"123")
	if err := os.WriteFile(partial, []byte(identityHeader+"\n0123"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(partial, old, old); err != nil {
		t.Fatal(err)
	}
	a, err := LoadIdentity(dir)
	if err != nil {
		t.Fatalf("a start after a partial write: %v", err)
	}
	if _, err := os.Stat(partial); !os.IsNotExist(err) {
		t.Fatalf("the stale temporary file is still there: %v", err)
	}
	b, err := LoadIdentity(dir)
	if err != nil || b.NodeID() != a.NodeID() {
		t.Fatalf("the key made is not the one loaded next: %v", err)
	}
	if runtime.GOOS != "windows" {
		st, _ := os.Stat(filepath.Join(dir, "identity.key"))
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("identity.key mode %o", st.Mode().Perm())
		}
	}
	left, _ := filepath.Glob(filepath.Join(dir, identityTemp+"*"))
	if len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

// Starts racing on an empty home all end with the same key: the one
// published first is never replaced.
//
// Requirements: D1
func TestStartsRacingOnANewHomeShareOneIdentity(t *testing.T) {
	dir := t.TempDir()
	ids := make([]string, 8)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Go(func() {
			id, err := LoadIdentity(dir)
			if err != nil {
				t.Error(err)
				return
			}
			ids[i] = id.NodeID()
		})
	}
	wg.Wait()
	for _, id := range ids[1:] {
		if id != ids[0] {
			t.Fatalf("two starts made different keys: %v", ids)
		}
	}
}

// A file system without hard links (the link fails with anything but
// "exists") still gets a new identity, by rename under a lock, and starts
// racing there still end with one key, never replaced.
//
// Requirements: D1
func TestANewIdentityIsPublishedWhereHardLinksAreRefused(t *testing.T) {
	old := linkFile
	linkFile = func(string, string) error { return &os.LinkError{Op: "link", Err: syscall.EPERM} }
	t.Cleanup(func() { linkFile = old })
	dir := t.TempDir()
	ids := make([]string, 8)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Go(func() {
			id, err := LoadIdentity(dir)
			if err != nil {
				t.Error(err)
				return
			}
			ids[i] = id.NodeID()
		})
	}
	wg.Wait()
	for _, id := range ids[1:] {
		if id != ids[0] {
			t.Fatalf("two starts made different keys: %v", ids)
		}
	}
	left, _ := filepath.Glob(filepath.Join(dir, ".identity.key-*"))
	if len(left) != 1 || filepath.Base(left[0]) != identityLock {
		t.Fatalf("left behind: %v", left)
	}
}

// Where hard links are refused, two starts that find a stale lock file
// (left by a start that stopped) cannot both pass the absence check: the
// lock is the system's, released on crash, so the lock file's presence or
// age means nothing. Exactly one key is published, never replaced, and
// every start ends with it.
//
// Requirements: D1
func TestFallbackPublishersAfterAStaleLockEndWithOneIdentity(t *testing.T) {
	old := linkFile
	linkFile = func(string, string) error { return &os.LinkError{Op: "link", Err: syscall.EPERM} }
	t.Cleanup(func() { linkFile = old })
	for round := 0; round < 10; round++ {
		dir := t.TempDir()
		lock := filepath.Join(dir, identityLock)
		if err := os.WriteFile(lock, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		stale := time.Now().Add(-time.Hour)
		if err := os.Chtimes(lock, stale, stale); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "identity.key")
		const n = 4
		keys := make([]*core.PrivateKey, n)
		wins := make([]bool, n)
		var wg sync.WaitGroup
		for i := range n {
			k, err := core.GenerateKey()
			if err != nil {
				t.Fatal(err)
			}
			keys[i] = k
			wg.Go(func() {
				won, err := publishIdentity(dir, path, keys[i])
				if err != nil {
					t.Error(err)
				}
				wins[i] = won
			})
		}
		wg.Wait()
		winner := -1
		for i, w := range wins {
			if w {
				if winner >= 0 {
					t.Fatalf("round %d: publishers %d and %d both published", round, winner, i)
				}
				winner = i
			}
		}
		if winner < 0 {
			t.Fatalf("round %d: no publisher won", round)
		}
		ids := make([]string, n)
		for i := range ids {
			wg.Go(func() {
				id, err := LoadIdentity(dir)
				if err != nil {
					t.Error(err)
					return
				}
				ids[i] = id.NodeID()
			})
		}
		wg.Wait()
		want := (&Identity{Key: keys[winner]}).NodeID()
		for _, id := range ids {
			if id != want {
				t.Fatalf("round %d: a start got %s, the published key is %s", round, id, want)
			}
		}
	}
}

// The cleanup of stale temporary files removes only regular files of the
// exact temporary name: never a directory, a link, or another name that
// starts the same way.
//
// Requirements: D1
func TestTheIdentityCleanupRemovesOnlyItsOwnTemporaryFiles(t *testing.T) {
	dir := t.TempDir()
	keep := []string{identityTemp + "backup", identityTemp + "12x", "identity.key-new-1"}
	for _, n := range keep {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sub := filepath.Join(dir, identityTemp+"77")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	keep = append(keep, identityTemp+"77")
	gone := filepath.Join(dir, identityTemp+"4242")
	if err := os.WriteFile(gone, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	for _, n := range append(keep, identityTemp+"4242") {
		_ = os.Chtimes(filepath.Join(dir, n), old, old)
	}
	if _, err := LoadIdentity(dir); err != nil {
		t.Fatal(err)
	}
	for _, n := range keep {
		if _, err := os.Lstat(filepath.Join(dir, n)); err != nil {
			t.Errorf("%s was removed", n)
		}
	}
	if _, err := os.Lstat(gone); !os.IsNotExist(err) {
		t.Error("a stale temporary file was kept")
	}
}

// A start whose new key's name cannot be made durable (the directory sync
// fails) fails rather than run on a key a crash could lose; the next start
// syncs again before it uses the key left there, and fails while it still
// cannot.
//
// Requirements: D1
func TestAStartFailsWhenTheNewIdentityCannotBeMadeDurable(t *testing.T) {
	old := syncDir
	t.Cleanup(func() { syncDir = old })
	syncDir = func(string) error { return syscall.EIO }
	dir := t.TempDir()
	if _, err := LoadIdentity(dir); err == nil || !errors.Is(err, syscall.EIO) {
		t.Fatalf("first start: %v, want the sync's failure", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "identity.key")); err != nil {
		t.Fatalf("the published key: %v", err)
	}
	if _, err := LoadIdentity(dir); err == nil {
		t.Fatal("a start used the key while its directory still could not be synced")
	}
	synced := 0
	syncDir = func(d string) error { synced++; return old(d) }
	if _, err := LoadIdentity(dir); err != nil || synced == 0 {
		t.Fatalf("a start once the sync works: %v (synced %d)", err, synced)
	}
}
