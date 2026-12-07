package peer

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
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
