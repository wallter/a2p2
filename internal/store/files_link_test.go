package store

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

var errNoRecord = errors.New("the record cannot be built (test)")

// placeStaged runs a send up to the building of its record, which looks and then fails.
func placeStaged(t *testing.T, s *Store, sf SendFiles, look func()) error {
	t.Helper()
	_, err := s.WriteWithFiles(context.Background(), t0, sf, core.Manifest{}, func(*Reader) (*core.VerifiedRecord, error) {
		look()
		return nil, errNoRecord
	})
	return err
}

func statOf(t *testing.T, path string) os.FileInfo {
	t.Helper()
	st, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func onlyBlobs(t *testing.T, s *Store, when string) {
	t.Helper()
	for _, n := range roomBlobs(t, s) {
		if isTmpName(n) {
			t.Errorf("%s: a temporary file is left", when)
		}
	}
}

func TestAnApprovedFileIsPutInPlaceWithoutWritingItAgain(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	const text = "written once"
	sf := stagedSend(t, s, "q_"+strings.Repeat("1", 32), text, t0)
	stagedPath, blob := s.abs(stageRel(sf.Request, 0)), s.blobPath(testRoom, sf.Files[0].SHA384)
	staged := statOf(t, stagedPath)
	for _, try := range []string{"first", "after a failure"} {
		looked := false
		if err := placeStaged(t, s, sf, func() {
			looked = true
			if !os.SameFile(staged, statOf(t, blob)) {
				t.Errorf("%s: the blob is another file than the one staged", try)
			}
			onlyBlobs(t, s, try)
		}); !errors.Is(err, errNoRecord) || !looked {
			t.Fatalf("%s: %v", try, err)
		}
		if left := roomBlobs(t, s); len(left) != 0 {
			t.Errorf("%s: a send that failed left %v", try, left)
		}
		if err := s.CheckStaged(sf.Request, 0, sf.Files[0].SHA384, int64(len(text))); err != nil {
			t.Fatalf("%s: the staged file is gone or changed: %v", try, err)
		}
	}
	// A crash after the file was put in place leaves both names of it.
	if err := os.Link(stagedPath, blob); err != nil {
		t.Fatal(err)
	}
	if err := placeStaged(t, s, sf, func() { onlyBlobs(t, s, "after a crash") }); !errors.Is(err, errNoRecord) {
		t.Fatal(err)
	}
}

func TestAStagedFileThatChangedIsNotSentWhetherLinkedOrCopied(t *testing.T) {
	for _, links := range []bool{true, false} {
		s, _ := openTest(t)
		sf := stagedSend(t, s, "q_"+strings.Repeat("2", 32), "approved", t0)
		if !links {
			was := linkStaged
			linkStaged = func(*os.Root, string, string) error { return errors.ErrUnsupported }
			t.Cleanup(func() { linkStaged = was })
		}
		staged := s.abs(stageRel(sf.Request, 0))
		blob := s.blobPath(testRoom, sf.Files[0].SHA384)
		if err := placeStaged(t, s, sf, func() {
			if got := os.SameFile(statOf(t, staged), statOf(t, blob)); got != links {
				t.Errorf("links %v: the same file: %v", links, got)
			}
		}); !errors.Is(err, errNoRecord) {
			t.Fatalf("links %v: %v", links, err)
		}
		if err := os.WriteFile(staged, []byte("Approved"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := placeStaged(t, s, sf, func() { t.Error("a changed file came to the record") }); !errors.Is(err, ErrStagingChanged) {
			t.Fatalf("links %v: %v, want %v", links, err, ErrStagingChanged)
		}
		if left := roomBlobs(t, s); len(left) != 0 {
			t.Errorf("links %v: a refused file left %v", links, left)
		}
	}
}
