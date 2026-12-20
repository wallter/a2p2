//go:build !windows

package store

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAQueuedDeletionThatFailsIsKeptAndTriedAgain(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("as root a read-only directory does not refuse a removal")
	}
	s, _ := openDurableTest(t)
	ctx := context.Background()
	msg, sha := strings.Repeat("1", 32), strings.Repeat("f", 64)
	rel := partRel(testRoom, msg, sha)
	p := s.abs(rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("part"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(p), 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Dir(p), 0o700)
	if err := s.tx(ctx, func(tx *sql.Tx) error {
		return trash(tx, rel, "part", testRoom, msg, sha, 0, "", t0)
	}); err != nil {
		t.Fatal(err)
	}
	s.RunTrash(ctx)
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM file_trash WHERE path = ?`, rel).Scan(&n); err != nil || n != 1 || !exists(p) {
		t.Fatalf("a failed deletion was forgotten: %d %v", n, err)
	}
	if err := os.Chmod(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	s.RunTrash(ctx)
	if err := s.db.QueryRow(`SELECT count(*) FROM file_trash WHERE path = ?`, rel).Scan(&n); err != nil || n != 0 || exists(p) {
		t.Fatalf("the retry did not complete: %d %v", n, err)
	}
}

func TestARemovalWhoseDirectorySyncFailedStaysQueuedUntilASyncSucceeds(t *testing.T) {
	s, _ := openDurableTest(t)
	ctx := context.Background()
	msg, sha := strings.Repeat("2", 32), strings.Repeat("e", 64)
	rel := partRel(testRoom, msg, sha)
	p := s.abs(rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("part"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.tx(ctx, func(tx *sql.Tx) error {
		return trash(tx, rel, "part", testRoom, msg, sha, 0, "", t0)
	}); err != nil {
		t.Fatal(err)
	}
	fail := true
	syncDirFails = func(string) bool { return fail }
	defer func() { syncDirFails = nil }()
	queued := func() int {
		var n int
		if err := s.db.QueryRow(`SELECT count(*) FROM file_trash WHERE path = ?`, rel).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	s.RunTrash(ctx)
	if exists(p) || queued() != 1 {
		t.Fatalf("after a removal whose sync failed: exists %v, queued %d", exists(p), queued())
	}
	s.RunTrash(ctx)
	if queued() != 1 {
		t.Fatal("an absent path left the queue without a successful sync")
	}
	fail = false
	s.RunTrash(ctx)
	if queued() != 0 {
		t.Fatal("the entry stayed after a sync succeeded")
	}
}

func TestAnApprovalWhoseBytesCannotBeWrittenFailsWithoutAPath(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("as root a read-only directory does not refuse a write")
	}
	s, _ := openDurableTest(t)
	dir := s.abs("blobs/" + testRoom)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	err := s.putBlob(testRoom, strings.Repeat("c", 64), func(w io.Writer) error { _, err := w.Write([]byte("x")); return err })
	var fe *FileError
	if !errors.As(err, &fe) || fe.Op == "" || fe.Code == "" || strings.Contains(err.Error(), s.FileRoot()) {
		t.Fatalf("putBlob refused with %v", err)
	}
}

func TestACopyIsNeverWrittenThroughALinkInTheFilesDirectory(t *testing.T) {
	t.Parallel()
	for _, at := range []string{"room", "files"} {
		t.Run(at, func(t *testing.T) {
			s, _ := openDurableTest(t)
			ctx := context.Background()
			tf := newTestFiles(t, s, 1, "", "linked away")
			receive(t, s, tf.msg.ID(), tf.sha, tf.data, nil)
			outside := t.TempDir()
			link := filepath.Join(s.FileRoot(), "files", testRoom)
			if at == "files" {
				link = filepath.Join(s.FileRoot(), "files")
				if err := os.MkdirAll(filepath.Join(outside, testRoom), 0o700); err != nil {
					t.Fatal(err)
				}
			} else if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, link); err != nil {
				t.Fatal(err)
			}
			if _, err := s.PublishCopy(ctx, CopyReq{Room: testRoom, Msg: tf.msg.ID(), SHA384: tf.sha, Agent: "alice", Name: "a.txt",
				Size: int64(len(tf.data))}, nil, nil); !errors.Is(err, ErrBadPath) {
				t.Fatalf("through a link: %v", err)
			}
			_ = filepath.Walk(outside, func(p string, fi os.FileInfo, err error) error {
				if err == nil && !fi.IsDir() {
					t.Errorf("written outside: %s", p)
				}
				return nil
			})
		})
	}
}

func TestBlobRowsAreNotCommittedIfDirectorySyncFails(t *testing.T) {
	s, _ := openDurableTest(t)
	ctx := context.Background()
	tf := newTestFiles(t, s, 1, "", "sync fails")
	p, err := s.ReservePart(ctx, testRoom, tf.msg.ID(), tf.sha, int64(len(tf.data)), t0)
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.OpenPart(p, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(tf.data); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.PartHave(ctx, p, int64(len(tf.data))); err != nil {
		t.Fatal(err)
	}
	blobDir := s.abs("blobs/" + testRoom)
	var fired atomic.Bool
	syncDirFails = func(dir string) bool {
		if dir == blobDir {
			fired.Store(true)
			return true
		}
		return false
	}
	defer func() { syncDirFails = nil }()
	if err := s.CommitPart(ctx, p, HowReceived, nil, t0, nil); err == nil {
		t.Fatal("CommitPart succeeded despite blob directory sync failure")
	}
	if !fired.Load() {
		t.Fatal("syncDirFails hook did not fire for blob directory")
	}
	var nf, nfor int
	if err := s.db.QueryRow(`SELECT count(*) FROM files WHERE room = ? AND sha256 = ?`, testRoom, tf.sha).Scan(&nf); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM file_for WHERE room = ? AND sha256 = ?`, testRoom, tf.sha).Scan(&nfor); err != nil {
		t.Fatal(err)
	}
	if nf != 0 || nfor != 0 {
		t.Fatalf("committed rows after failed directory sync: files=%d file_for=%d", nf, nfor)
	}
}
