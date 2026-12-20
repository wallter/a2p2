//go:build !windows

package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

func TestALapsedWantChargesNothingWhenTheStartCannotRemoveAPart(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	s, _ := openTest(t)
	ctx := context.Background()
	s.SetFileBudgets(100, 1000)

	msg, sha := strings.Repeat("0123456789abcdef", 4), "a"+strings.Repeat("0", 95)
	author := strings.Repeat("b", 64)
	if issued, err := s.IssueWant(ctx, FileWant{Room: testRoom, Msg: msg, Version: msg, SHA384: sha,
		Author: author, Size: 100, At: t0}); err != nil || !issued {
		t.Fatalf("the want was not issued: %v %v", issued, err)
	}
	now := t0
	for range 4 {
		now = now.Add(core.WantRepeat)
		if _, err := s.WantsToSend(ctx, testRoom, author, func() time.Time { return now }, 16, core.WantRepeat, nil); err != nil {
			t.Fatal(err)
		}
	}
	if r, m := usageOf(t, s); r != 0 || m != 0 {
		t.Fatalf("a lapsed want still reserves: %d, %d", r, m)
	}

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

	if r, m := usageOf(t, s); r != 7 || m != 7 {
		t.Errorf("the lapsed want's freed reservation is charged again: usage %d, %d, want 7, 7", r, m)
	}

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
