package store

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

func mustSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks unavailable on this host: %v", err)
		}
		t.Fatal(err)
	}
}

func TestAPlantedSymlinkAtAPartPathIsRejectedAndTheCanaryUntouched(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	canary := filepath.Join(t.TempDir(), "canary")
	orig := []byte("the canary that must not be read or truncated")
	if err := os.WriteFile(canary, orig, 0o600); err != nil {
		t.Fatal(err)
	}
	data := []byte("staged part bytes")
	sha := core.SHA384Hex(data)
	msg := mk(t, fileKey, core.RecordFields{Text: "part"}).ID()
	p := FilePart{Room: testRoom, Msg: msg, SHA384: sha, Size: int64(len(data))}
	rel := partRel(testRoom, msg, sha)
	if err := os.MkdirAll(filepath.Dir(s.abs(rel)), 0o700); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, canary, s.abs(rel))
	if _, err := s.OpenPart(p, 0); err == nil {
		t.Fatal("OpenPart followed an external symlink at the part file")
	}
	if _, err := s.PartBytes(p, 1<<20); err == nil {
		t.Fatal("PartBytes followed an external symlink at the part file")
	}
	if _, err := s.PartSHA384(p); err == nil {
		t.Fatal("PartSHA384 followed an external symlink at the part file")
	}
	if b, rerr := os.ReadFile(canary); rerr != nil || string(b) != string(orig) {
		t.Fatalf("the external canary was touched: %q %v", b, rerr)
	}

	sibSha := core.SHA384Hex([]byte("sibling part"))
	sibPath := s.abs(partRel(testRoom, msg, sibSha))
	sibOrig := []byte("sibling bytes that must remain intact")
	if err := os.WriteFile(sibPath, sibOrig, 0o600); err != nil {
		t.Fatal(err)
	}
	linkSha := core.SHA384Hex([]byte("link to sibling"))
	linkPart := FilePart{Room: testRoom, Msg: msg, SHA384: linkSha, Size: int64(len(sibOrig))}
	mustSymlink(t, sibSha, s.abs(partRel(testRoom, msg, linkSha)))
	if _, err := s.OpenPart(linkPart, 0); err == nil {
		t.Fatal("OpenPart followed a relative sibling symlink")
	}
	if _, err := s.PartBytes(linkPart, 1<<20); err == nil {
		t.Fatal("PartBytes followed a relative sibling symlink")
	}
	if _, err := s.PartSHA384(linkPart); err == nil {
		t.Fatal("PartSHA384 followed a relative sibling symlink")
	}
	if b, rerr := os.ReadFile(sibPath); rerr != nil || string(b) != string(sibOrig) {
		t.Fatalf("the sibling canary was touched: %q %v", b, rerr)
	}
}

func TestAPlantedSymlinkDirComponentAboveAPartIsRejected(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	sha := core.SHA384Hex([]byte("x"))
	msg := mk(t, fileKey, core.RecordFields{Text: "dir"}).ID()
	rel := partRel(testRoom, msg, sha)
	partDir := filepath.Dir(s.abs(rel))
	if err := os.MkdirAll(partDir, 0o700); err != nil {
		t.Fatal(err)
	}
	canary := filepath.Join(t.TempDir(), "canary")
	if err := os.Mkdir(canary, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(canary, sha), []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(partDir); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, canary, partDir)
	p := FilePart{Room: testRoom, Msg: msg, SHA384: sha, Size: 10}
	if _, err := s.OpenPart(p, 0); err == nil {
		t.Fatal("OpenPart descended a planted symlink directory")
	}
	if _, err := s.PartBytes(p, 1<<20); err == nil {
		t.Fatal("PartBytes descended a planted symlink directory")
	}
	if _, err := s.PartSHA384(p); err == nil {
		t.Fatal("PartSHA384 descended a planted symlink directory")
	}
}

func TestAPlantedSymlinkAtABlobPathIsRejectedAndTheCanaryUntouched(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	canary := filepath.Join(t.TempDir(), "blob-canary")
	orig := []byte("outside blob canary")
	if err := os.WriteFile(canary, orig, 0o600); err != nil {
		t.Fatal(err)
	}
	sha := core.SHA384Hex(orig)
	blobDir := filepath.Dir(s.blobPath(testRoom, sha))
	if err := os.MkdirAll(blobDir, 0o700); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, canary, s.blobPath(testRoom, sha))
	if f, err := s.OpenBlob(testRoom, sha); err == nil {
		f.Close()
		t.Fatal("OpenBlob followed an external symlink")
	}

	sibSha := core.SHA384Hex([]byte("real sibling blob"))
	if err := os.WriteFile(s.blobPath(testRoom, sibSha), []byte("real sibling blob"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkSha := core.SHA384Hex([]byte("linked sibling blob"))
	mustSymlink(t, sibSha, s.blobPath(testRoom, linkSha))
	if f, err := s.OpenBlob(testRoom, linkSha); err == nil {
		f.Close()
		t.Fatal("OpenBlob followed a relative sibling symlink")
	}
	if b, rerr := os.ReadFile(canary); rerr != nil || string(b) != string(orig) {
		t.Fatalf("the blob canary was touched: %q %v", b, rerr)
	}
}

func TestAPlantedSymlinkInStagingIsRejectedWithoutReadingTarget(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	req := "q_" + strings.Repeat("a", 32)
	payload := []byte("secret-target-bytes")
	sha := core.SHA384Hex(payload)

	stageDir := s.abs(stageDirRel(req))
	if err := os.MkdirAll(stageDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stageDir, "1"), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, "1", filepath.Join(stageDir, "0"))

	if err := s.CheckStaged(req, 0, sha, int64(len(payload))); err == nil {
		t.Fatal("CheckStaged followed a relative sibling symlink")
	}
	if matched, err := s.ScanStaged(req, 0, 64, 0, func([]byte) bool { return true }); err == nil || matched {
		t.Fatalf("ScanStaged followed a relative sibling symlink: matched=%v err=%v", matched, err)
	}
	if err := s.copyApproved(testRoom, req, 0, sha, int64(len(payload))); err == nil {
		t.Fatal("copyApproved followed a relative sibling symlink")
	}
	if _, err := os.Lstat(s.blobPath(testRoom, sha)); err == nil {
		t.Fatal("copyApproved published a blob from a symlinked staging leaf")
	}

	req2 := "q_" + strings.Repeat("b", 32)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "0"), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	stageDir2 := s.abs(stageDirRel(req2))
	if err := os.MkdirAll(filepath.Dir(stageDir2), 0o700); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, outside, stageDir2)

	if err := s.CheckStaged(req2, 0, sha, int64(len(payload))); err == nil {
		t.Fatal("CheckStaged descended a symlinked staging directory")
	}
	if matched, err := s.ScanStaged(req2, 0, 64, 0, func([]byte) bool { return true }); err == nil || matched {
		t.Fatalf("ScanStaged descended a symlinked staging directory: matched=%v err=%v", matched, err)
	}
	if err := s.copyApproved(testRoom, req2, 0, sha, int64(len(payload))); err == nil {
		t.Fatal("copyApproved descended a symlinked staging directory")
	}
}

func TestARegularPartStillRoundTripsThroughTheSymlinkSafeOpens(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := context.Background()
	data := []byte("regular part bytes")
	sha := core.SHA384Hex(data)
	msg := mk(t, fileKey, core.RecordFields{Text: "ok"}).ID()
	p, err := s.ReservePart(ctx, testRoom, msg, sha, int64(len(data)), t0)
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.OpenPart(p, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(data); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := s.PartHave(ctx, p, int64(len(data))); err != nil {
		t.Fatal(err)
	}
	if b, err := s.PartBytes(p, 1<<20); err != nil || string(b) != string(data) {
		t.Fatalf("part bytes %q %v", b, err)
	}
	if got, err := s.PartSHA384(p); err != nil || got != sha {
		t.Fatalf("part hash %s %v", got, err)
	}
}

func TestACopyReplacedByADirectoryOrLinkIsDroppedAtStart(t *testing.T) {
	t.Parallel()
	s, dbPath := openTest(t)
	ctx := context.Background()
	tf := newTestFiles(t, s, 1, "", "copy bytes for start sweep")
	receive(t, s, tf.msg.ID(), tf.msha, tf.man, &tf.m)
	receive(t, s, tf.msg.ID(), tf.sha, tf.data, nil)

	cDir, err := s.PublishCopy(ctx, CopyReq{Room: testRoom, Msg: tf.msg.ID(), SHA384: tf.sha, Agent: "alice", Name: "dir.txt", Size: int64(len(tf.data))}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	cLink, err := s.PublishCopy(ctx, CopyReq{Room: testRoom, Msg: tf.msg.ID(), SHA384: tf.sha, Agent: "bob", Name: "link.txt", Size: int64(len(tf.data))}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	dirCopyPath := s.CopyPath(cDir.Path)
	linkCopyPath := s.CopyPath(cLink.Path)
	if err := os.Remove(dirCopyPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dirCopyPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Remove(linkCopyPath); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "other")
		if err := os.WriteFile(target, tf.data, 0o600); err != nil {
			t.Fatal(err)
		}
		mustSymlink(t, target, linkCopyPath)
	}
	s.Close()

	s2, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if err := s2.ReconcileFiles(ctx); err != nil {
		t.Fatal(err)
	}

	var count int
	if err := s2.db.QueryRow(`SELECT count(*) FROM file_copies WHERE room = ? AND path = ?`, testRoom, cDir.Path).Scan(&count); err != nil || count != 0 {
		t.Fatalf("directory-replaced copy row was not dropped at start: count=%d err=%v", count, err)
	}
	if runtime.GOOS != "windows" {
		if err := s2.db.QueryRow(`SELECT count(*) FROM file_copies WHERE room = ? AND path = ?`, testRoom, cLink.Path).Scan(&count); err != nil || count != 0 {
			t.Fatalf("symlink-replaced copy row was not dropped at start: count=%d err=%v", count, err)
		}
	}
}

func TestAStartDropsEveryPartSoATransferCutByACrashStartsFromZero(t *testing.T) {
	t.Parallel()
	s, path := openTest(t)
	ctx := context.Background()
	tf := newTestFiles(t, s, 1, "", "a part of a file")
	other := newTestFiles(t, s, 2, tf.msg.ID(), "another part")
	short := newTestFiles(t, s, 3, other.msg.ID(), "a short part")
	var paths []string
	for i, x := range []testFiles{tf, other, short} {
		p, err := s.ReservePart(ctx, testRoom, x.msg.ID(), x.sha, int64(len(x.data)), t0)
		if err != nil {
			t.Fatal(err)
		}
		if i > 0 {
			f, err := s.OpenPart(p, 0)
			if err != nil {
				t.Fatal(err)
			}
			n := len(x.data)
			if i == 2 {
				n = 3
			}
			f.Write(x.data[:n])
			f.Close()
		}

		if err := s.PartHave(ctx, p, int64(len(x.data))); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, s.abs(partRel(testRoom, x.msg.ID(), x.sha)))
	}
	s.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.ReconcileFiles(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM file_parts`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("parts after the start: %d %v", n, err)
	}
	for _, p := range paths {
		if exists(p) {
			t.Fatalf("a part file survived the start: %s", p)
		}
	}
	receive(t, s, other.msg.ID(), other.sha, other.data, nil)
}
