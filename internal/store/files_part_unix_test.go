//go:build !windows

package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

func runPromptly(t *testing.T, name string, fn func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("%s opened a FIFO without error", name)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("%s blocked on a FIFO without a writer", name)
	}
}

func TestAPlantedFIFOAtPartBlobOrStagingFailsPromptlyWithoutBlocking(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	sha := core.SHA384Hex([]byte("fifo"))
	msg := mk(t, fileKey, core.RecordFields{Text: "fifo"}).ID()
	p := FilePart{Room: testRoom, Msg: msg, SHA384: sha, Size: 4}

	partPath := s.abs(partRel(testRoom, msg, sha))
	if err := os.MkdirAll(filepath.Dir(partPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(partPath, 0o600); err != nil {
		t.Fatal(err)
	}
	runPromptly(t, "OpenPart", func() error {
		f, err := s.OpenPart(p, 0)
		if f != nil {
			f.Close()
		}
		return err
	})
	runPromptly(t, "PartBytes", func() error {
		_, err := s.PartBytes(p, 64)
		return err
	})
	runPromptly(t, "PartSHA384", func() error {
		_, err := s.PartSHA384(p)
		return err
	})

	blobPath := s.blobPath(testRoom, sha)
	if err := os.MkdirAll(filepath.Dir(blobPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(blobPath, 0o600); err != nil {
		t.Fatal(err)
	}
	runPromptly(t, "OpenBlob", func() error {
		f, err := s.OpenBlob(testRoom, sha)
		if f != nil {
			f.Close()
		}
		return err
	})

	req := "q_" + strings.Repeat("c", 32)
	stageFile := s.abs(stageRel(req, 0))
	if err := os.MkdirAll(filepath.Dir(stageFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(stageFile, 0o600); err != nil {
		t.Fatal(err)
	}
	runPromptly(t, "CheckStaged", func() error {
		return s.CheckStaged(req, 0, sha, 4)
	})
	runPromptly(t, "StagedHead", func() error {
		_, err := s.StagedHead(req, 0, 64)
		return err
	})
	runPromptly(t, "ScanStaged", func() error {
		_, err := s.ScanStaged(req, 0, 64, 0, func([]byte) bool { return false })
		return err
	})
	runPromptly(t, "copyApproved", func() error {
		return s.copyApproved(testRoom, req, 0, sha, 4)
	})

	ctx := context.Background()
	realBytes := []byte("verified bytes over fifo")
	realSHA := core.SHA384Hex(realBytes)
	tf := newTestFiles(t, s, 1, "", string(realBytes))
	pReal, err := s.ReservePart(ctx, testRoom, tf.msg.ID(), realSHA, int64(len(realBytes)), t0)
	if err != nil {
		t.Fatal(err)
	}
	wf, err := s.OpenPart(pReal, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wf.Write(realBytes); err != nil {
		t.Fatal(err)
	}
	wf.Close()
	if err := s.PartHave(ctx, pReal, int64(len(realBytes))); err != nil {
		t.Fatal(err)
	}
	destBlob := s.blobPath(testRoom, realSHA)
	if err := os.MkdirAll(filepath.Dir(destBlob), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(destBlob, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.CommitPart(ctx, pReal, HowReceived, nil, t0, nil) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("CommitPart over destination FIFO failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("CommitPart blocked on destination FIFO without a writer")
	}
	got, err := os.ReadFile(destBlob)
	if err != nil || string(got) != string(realBytes) {
		t.Fatalf("CommitPart over FIFO produced %q (%v), want %q", got, err, realBytes)
	}
}
