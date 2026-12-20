package node

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

// Close the only connection before copying so the schema is checkpointed.
// Only new node fixtures use the image. Restarts reopen their own database.
var emptyDatabase = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "a2p2-schema-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "a2p2.db")
	st, err := store.OpenTest(path)
	if err != nil {
		return nil, err
	}
	if err = st.Close(); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
})

func fixturePath(t testing.TB) string {
	t.Helper()
	data, err := emptyDatabase()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "a2p2.db")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
