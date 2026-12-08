//go:build !windows

package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

// TestAWithdrawnBlobWhoseRemovalFailsStillCounts: a withdrawn file's blob
// is queued by the sweep; its removal fails (the directory is read-only,
// as a file held open is on Windows). While its file is on disk its bytes
// count against the room's and the machine's budget; once a later run
// removes it they stop counting.
// Requirements: F7, F10
func TestAWithdrawnBlobWhoseRemovalFailsStillCounts(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	s, _ := openTest(t)
	ctx := context.Background()
	tf := newTestFiles(t, s, 1, "", "bytes withdrawn but still on disk")
	receive(t, s, tf.msg.ID(), tf.sha, tf.data, nil)
	held, _ := usageOf(t, s)
	if held < int64(len(tf.data)) {
		t.Fatalf("held bytes not counted: %d", held)
	}
	dir := s.abs("blobs/" + testRoom)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	wd := mk(t, fileKey, core.RecordFields{Seq: 2, Prev: tf.msg.ID(), Kind: core.KindWithdraw, Ref: tf.msg.ID()})
	wantOutcome(t, put(t, s, wd, t0), OutcomeStored)
	_, err := s.SweepFiles(ctx, testRoom, "", t0)
	if err == nil {
		s.RunTrash(ctx)
	}
	if cerr := os.Chmod(dir, 0o700); cerr != nil {
		t.Fatal(cerr)
	}
	if err != nil {
		t.Fatal(err)
	}
	if !exists(s.blobPath(testRoom, tf.sha)) {
		t.Fatal("the blob was removed through a read-only directory")
	}
	if r, m := usageOf(t, s); r != held || m != held {
		t.Errorf("a queued blob on disk: usage %d, %d, want %d", r, m, held)
	}
	s.RunTrash(ctx)
	if exists(s.blobPath(testRoom, tf.sha)) {
		t.Fatal("the next run did not remove the blob")
	}
	if r, m := usageOf(t, s); r != 0 || m != 0 {
		t.Errorf("after its removal: usage %d, %d", r, m)
	}
}

// TestARemovedBlobThatComesBackAndCannotBeRemovedIsChargedAgain: where a
// directory cannot be synced (Windows, taken here by dirSyncDurable), a
// failed publication's blobs are removed and marked unlinked. A power loss
// puts their files back; at the next start their removal fails (the
// directory is read-only). Their rows are charged again and retried by
// the next ordinary run, which removes them, and then they stop counting.
// Requirements: F7, F10
func TestARemovedBlobThatComesBackAndCannotBeRemovedIsChargedAgain(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	was := dirSyncDurable
	dirSyncDurable = false
	t.Cleanup(func() { dirSyncDurable = was })
	s, _ := openTest(t)
	ctx := context.Background()
	sf := stagedSend(t, s, "q_"+strings.Repeat("8", 32), "bytes that come back", t0)
	r0, m0 := usageOf(t, s)
	if _, err := s.WriteWithFiles(ctx, t0, sf, core.Manifest{}, func(*Reader) (*core.VerifiedRecord, error) {
		return nil, errors.New("the record cannot be built (test)")
	}); err == nil {
		t.Fatal("the publication succeeded")
	}
	rows, err := s.db.Query(`SELECT path, size FROM file_trash WHERE kind = 'blob' AND unlinked = 1`)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	var back int64
	for rows.Next() {
		var p string
		var n int64
		if err := rows.Scan(&p, &n); err != nil {
			t.Fatal(err)
		}
		paths, back = append(paths, p), back+n
	}
	rows.Close()
	if len(paths) != 2 {
		t.Fatalf("%d blob removals marked unlinked, want 2", len(paths))
	}
	for _, p := range paths { // the power loss undid the removals
		if err := os.WriteFile(s.abs(p), make([]byte, 1), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dir := s.abs("blobs/" + testRoom)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	err = s.ReconcileFiles(ctx) // the start: each removal fails
	if cerr := os.Chmod(dir, 0o700); cerr != nil {
		t.Fatal(cerr)
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		if !exists(s.abs(p)) {
			t.Fatalf("%s was removed through a read-only directory", p)
		}
	}
	if r, m := usageOf(t, s); r != r0+back || m != m0+back {
		t.Errorf("after the start: usage %d, %d, want %d, %d: bytes on disk are not charged", r, m, r0+back, m0+back)
	}
	s.RunTrash(ctx) // an ordinary run retries them, and now succeeds
	for _, p := range paths {
		if exists(s.abs(p)) {
			t.Errorf("%s was not retried by the next run", p)
		}
	}
	if r, m := usageOf(t, s); r != r0 || m != m0 {
		t.Errorf("after the retry: usage %d, %d, want %d, %d", r, m, r0, m0)
	}
}

// lockDir makes dir read-only, as a file held open is on Windows; unlock
// (also run at cleanup) makes it writable again.
func lockDir(t *testing.T, dir string) (unlock func()) {
	t.Helper()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	done := false
	unlock = func() {
		if !done {
			done = true
			if err := os.Chmod(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(unlock)
	return unlock
}

// TestAPartWhoseRemovalFailsStillCounts: a download that is dropped has its
// part queued with the size it counted; while the file stays on disk
// (the directory is read-only, as a file held open is on Windows) its bytes
// still count against both budgets, and stop once a later run removes it.
// Requirements: F7, F10
func TestAPartWhoseRemovalFailsStillCounts(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	s, _ := openTest(t)
	ctx := context.Background()
	tf := newTestFiles(t, s, 1, "", "a part dropped but still on disk")
	p, err := s.ReservePart(ctx, testRoom, tf.msg.ID(), tf.sha, int64(len(tf.data)), t0)
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.OpenPart(p, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.Write(tf.data[:5])
	f.Close()
	held, _ := usageOf(t, s)
	if held != int64(len(tf.data)) {
		t.Fatalf("the part counts %d, want its declared size %d", held, len(tf.data))
	}
	unlock := lockDir(t, filepath.Dir(s.abs(partRel(testRoom, tf.msg.ID(), tf.sha))))
	if err := s.DropPart(ctx, testRoom, tf.msg.ID(), tf.sha, t0); err != nil {
		t.Fatal(err)
	}
	if !exists(s.abs(partRel(testRoom, tf.msg.ID(), tf.sha))) {
		t.Fatal("the part was removed through a read-only directory")
	}
	if r, m := usageOf(t, s); r != held || m != held {
		t.Errorf("a queued part on disk: usage %d, %d, want %d", r, m, held)
	}
	unlock()
	s.RunTrash(ctx)
	if r, m := usageOf(t, s); r != 0 || m != 0 {
		t.Errorf("after its removal: usage %d, %d", r, m)
	}
}

// TestAStagedSendWhoseRemovalFailsStillCounts: a declined send's staging
// directory is queued with the bytes it held; while a failed removal keeps
// it on disk they count, and they stop once a later run removes it.
// Requirements: F6, F7
func TestAStagedSendWhoseRemovalFailsStillCounts(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	s, _ := openTest(t)
	ctx := context.Background()
	id := "q_" + strings.Repeat("9", 32)
	stagedSend(t, s, id, "staged bytes of a send that is declined", t0)
	held, _ := usageOf(t, s)
	if held == 0 {
		t.Fatal("a pending send's staged bytes are not counted")
	}
	unlock := lockDir(t, s.abs(stageDirRel(id)))
	if err := s.DecideSend(ctx, id, RequestDeclined, "no", t0); err != nil {
		t.Fatal(err)
	}
	if !exists(s.abs(stageDirRel(id))) {
		t.Fatal("the staging directory was removed through a read-only directory")
	}
	if r, m := usageOf(t, s); r != held || m != held {
		t.Errorf("a queued staging directory on disk: usage %d, %d, want %d", r, m, held)
	}
	unlock()
	s.RunTrash(ctx)
	if exists(s.abs(stageDirRel(id))) {
		t.Fatal("the next run did not remove the staging directory")
	}
	if r, m := usageOf(t, s); r != 0 || m != 0 {
		t.Errorf("after its removal: usage %d, %d", r, m)
	}
}

// TestACopyWhoseRemovalFailsStillCounts: a withdrawn file's copy is queued
// with its size; while a failed removal keeps it on disk it counts, as it
// did while handed to the agent, and stops once a later run removes it.
// Requirements: F7, F10
func TestACopyWhoseRemovalFailsStillCounts(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	s, _ := openTest(t)
	ctx := context.Background()
	tf := newTestFiles(t, s, 1, "", "a copy withdrawn but still on disk")
	receive(t, s, tf.msg.ID(), tf.sha, tf.data, nil)
	c, err := s.PublishCopy(ctx, CopyReq{Room: testRoom, Msg: tf.msg.ID(), SHA384: tf.sha, Agent: "alice", Name: "a.txt", Size: int64(len(tf.data))}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	n := int64(len(tf.data))
	if r, _ := usageOf(t, s); r != 2*n {
		t.Fatalf("blob and copy count %d, want %d", r, 2*n)
	}
	unlock := lockDir(t, filepath.Dir(s.CopyPath(c.Path)))
	wd := mk(t, fileKey, core.RecordFields{Seq: 2, Prev: tf.msg.ID(), Kind: core.KindWithdraw, Ref: tf.msg.ID()})
	wantOutcome(t, put(t, s, wd, t0), OutcomeStored)
	if _, err := s.SweepFiles(ctx, testRoom, "", t0); err != nil {
		t.Fatal(err)
	}
	s.RunTrash(ctx)
	if !exists(s.CopyPath(c.Path)) {
		t.Fatal("the copy was removed through a read-only directory")
	}
	if r, m := usageOf(t, s); r != n || m != n {
		t.Errorf("a queued copy on disk: usage %d, %d, want %d", r, m, n)
	}
	unlock()
	s.RunTrash(ctx)
	if r, m := usageOf(t, s); r != 0 || m != 0 {
		t.Errorf("after its removal: usage %d, %d", r, m)
	}
}

// TestAPartDroppedAgainAfterAFailedRemovalKeepsItsCharge: a part dropped
// while its file cannot be removed is queued with its size; dropping it
// again (a transfer's cleanup that finds no live row) must not queue it at
// zero and free the budget while the file is still on disk.
// Requirements: F7
func TestAPartDroppedAgainAfterAFailedRemovalKeepsItsCharge(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	s, _ := openTest(t)
	ctx := context.Background()
	tf := newTestFiles(t, s, 1, "", "a part dropped twice")
	p, err := s.ReservePart(ctx, testRoom, tf.msg.ID(), tf.sha, int64(len(tf.data)), t0)
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.OpenPart(p, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	held, _ := usageOf(t, s)
	lockDir(t, filepath.Dir(s.abs(partRel(testRoom, tf.msg.ID(), tf.sha))))
	if err := s.DropPart(ctx, testRoom, tf.msg.ID(), tf.sha, t0); err != nil {
		t.Fatal(err)
	}
	if err := s.tx(ctx, func(tx *sql.Tx) error {
		return trash(tx, partRel(testRoom, tf.msg.ID(), tf.sha), "part", testRoom, tf.msg.ID(), tf.sha, 0, "", t0)
	}); err != nil {
		t.Fatal(err)
	}
	if r, m := usageOf(t, s); r != held || m != held {
		t.Errorf("after a second, zero-size queueing: usage %d, %d, want %d", r, m, held)
	}
}

// TestAnUnnamedBlobAndPartTheStartCannotRemoveAreQueuedAndCounted: a start
// removes a blob and a part no row names; where the directory is read-only
// the removal fails and the files are queued with their size and room, so
// they count against the room's and the machine's budget and the next run
// removes them once it can (D87, issue 7).
// Requirements: F7, F10
func TestAnUnnamedBlobAndPartTheStartCannotRemoveAreQueuedAndCounted(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	s, _ := openTest(t)
	ctx := context.Background()
	sha := "a" + strings.Repeat("0", 95)
	msg := strings.Repeat("0123456789abcdef", 4)
	blob := s.blobPath(testRoom, sha)
	part := s.abs(partRel(testRoom, msg, sha))
	for p, n := range map[string]int{blob: 11, part: 7} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r0, m0 := usageOf(t, s)
	dirs := []string{filepath.Dir(blob), filepath.Dir(part)}
	for _, d := range dirs {
		if err := os.Chmod(d, 0o500); err != nil {
			t.Fatal(err)
		}
	}
	err := s.ReconcileFiles(ctx)
	for _, d := range dirs {
		if cerr := os.Chmod(d, 0o700); cerr != nil {
			t.Fatal(cerr)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	if !exists(blob) || !exists(part) {
		t.Fatal("a file was removed through a read-only directory")
	}
	if r, m := usageOf(t, s); r != r0+18 || m != m0+18 {
		t.Errorf("after the failed start: usage %d, %d, want %d, %d: bytes on disk are not counted", r, m, r0+18, m0+18)
	}
	s.RunTrash(ctx)
	if exists(blob) || exists(part) {
		t.Error("the next run did not remove the queued files")
	}
	if r, m := usageOf(t, s); r != r0 || m != m0 {
		t.Errorf("after the retry: usage %d, %d, want %d, %d", r, m, r0, m0)
	}
}
