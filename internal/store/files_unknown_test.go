package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAStartRemovesOnlyFilesWithNamesA2p2Generates(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	base := filepath.Join(s.FileRoot(), "blobs")
	sha := "a" + strings.Repeat("0", 95)
	keep := []string{
		filepath.Join(base, testRoom, "notes.txt"),
		filepath.Join(base, "README"),
		filepath.Join(base, ".staging", "mine", "a"),
	}
	gone := []string{
		s.blobPath(testRoom, sha),
		s.abs(partRel(testRoom, strings.Repeat("0123456789abcdef", 4), sha)),
	}
	for _, p := range append(append([]string{}, keep...), gone...) {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ReconcileFiles(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, p := range keep {
		if !exists(p) {
			t.Errorf("a start removed %s, a name a2p2 does not generate", p)
		}
	}
	for _, p := range gone {
		if exists(p) {
			t.Errorf("a start left %s, a2p2's own name with no row", p)
		}
	}
	if n := s.UnknownFiles(); n != int64(len(keep)) {
		t.Errorf("unknown files = %d, want %d", n, len(keep))
	}
}

func TestUnknownFilesAreCountedWithTheirTotalSize(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	base := filepath.Join(s.FileRoot(), "blobs")
	for p, n := range map[string]int{
		filepath.Join(base, testRoom, "notes.txt"):   100,
		filepath.Join(base, "README"):                23,
		filepath.Join(base, ".staging", "mine", "a"): 5,
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ReconcileFiles(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n, b := s.UnknownFiles(), s.UnknownBytes(); n != 3 || b != 128 {
		t.Errorf("unknown files %d (%d bytes), want 3 (128 bytes)", n, b)
	}
}
