//go:build !windows

package store

// A hunt for the files budgets, parts, trash and wants.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// TestALapsedWantChargesNothingWhenTheStartCannotRemoveAPart: a part
// file no row names — what a download cut by a restart left — is queued
// with its size when the start cannot remove it (D87); a part is charged
// at least what its live want declared (DESIGN 12), and a want that has
// lapsed has freed its reservation (PROTOCOL 10.4), so the bytes a lapsed
// want declared charge nothing: the queued file counts only what its file
// holds, and the room is not refused bytes that fit (F7).
// Requirements: F7, F9, F10
func TestALapsedWantChargesNothingWhenTheStartCannotRemoveAPart(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	s, _ := openTest(t)
	ctx := context.Background()
	s.SetFileBudgets(100, 1000)
	// A want of 100 bytes for a file no agent of this machine asked for,
	// lapsed after three answers to the author's pulls without the bytes.
	msg, sha := strings.Repeat("0123456789abcdef", 4), "a"+strings.Repeat("0", 95)
	author := strings.Repeat("b", 64)
	if issued, err := s.IssueWant(ctx, FileWant{Room: testRoom, Msg: msg, Version: msg, SHA384: sha,
		Author: author, Size: 100, At: t0}); err != nil || !issued {
		t.Fatalf("the want was not issued: %v %v", issued, err)
	}
	now := t0
	for range 4 { // three answers without the bytes, then the fourth lapses it
		now = now.Add(core.WantRepeat)
		if _, err := s.WantsToSend(ctx, testRoom, author, func() time.Time { return now }, 16, core.WantRepeat, nil); err != nil {
			t.Fatal(err)
		}
	}
	if r, m := usageOf(t, s); r != 0 || m != 0 {
		t.Fatalf("a lapsed want still reserves: %d, %d", r, m)
	}
	// A part file no row names, and a start that cannot remove it: the
	// directory is read-only, as a file held open is on Windows.
	part := s.abs(partRel(testRoom, msg, sha))
	if err := os.MkdirAll(filepath.Dir(part), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(part, make([]byte, 7), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(part), 0o500); err != nil {
		t.Fatal(err)
	}
	err := s.ReconcileFiles(ctx)
	if cerr := os.Chmod(filepath.Dir(part), 0o700); cerr != nil {
		t.Fatal(cerr)
	}
	if err != nil {
		t.Fatal(err)
	}
	if !exists(part) {
		t.Fatal("the part was removed through a read-only directory")
	}
	// The queued part counts its file's 7 bytes: the lapsed want freed
	// its reservation when it lapsed, and its declared size charges
	// nothing more.
	if r, m := usageOf(t, s); r != 7 || m != 7 {
		t.Errorf("the lapsed want's freed reservation is charged again: usage %d, %d, want 7, 7", r, m)
	}
	// The bytes charged for nothing refuse a want that fits the budget
	// without them: 7 counted plus 93 asked is the room's 100.
	msg2, sha2 := strings.Repeat("abcdef0123456789", 4), "b"+strings.Repeat("0", 95)
	if issued, err := s.IssueWant(ctx, FileWant{Room: testRoom, Msg: msg2, Version: msg2, SHA384: sha2,
		Author: author, Size: 93, At: t0}); err != nil || !issued {
		t.Errorf("a want that fits the budget is refused: %v %v", issued, err)
	}
	if err := s.DropWant(ctx, testRoom, msg2, sha2); err != nil {
		t.Fatal(err)
	}
	s.RunTrash(ctx)
	if exists(part) {
		t.Fatal("the next run did not remove the queued part")
	}
	if r, m := usageOf(t, s); r != 0 || m != 0 {
		t.Errorf("after the removal: usage %d, %d", r, m)
	}
}
