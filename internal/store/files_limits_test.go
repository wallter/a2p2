package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

func stagedSend(t *testing.T, s *Store, id, body string, created time.Time) SendFiles {
	t.Helper()
	src := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(src, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := s.StageFile(id, 0, src, core.MaxFileSize)
	if err != nil {
		t.Fatal(err)
	}
	f := StagedFile{N: 0, SHA384: st.SHA384, Size: st.Size}
	draft, _ := json.Marshal(draftFiles{Files: []StagedFile{f}})
	q := Request{ID: id, Kind: RequestSendFiles, Room: testRoom, Created: created, State: RequestPending, Draft: string(draft)}
	if err := s.CreateSendRequest(context.Background(), q, []StagedFile{f}, 0); err != nil {
		t.Fatal(err)
	}
	return SendFiles{Request: id, Room: testRoom, Manifest: []byte(`{"the":"manifest"}`), Files: []StagedFile{f}}
}

func usageOf(t *testing.T, s *Store) (int64, int64) {
	t.Helper()
	var r, m int64
	if err := s.View(context.Background(), func(rd *Reader) (err error) {
		r, m, err = rd.FileUsage(testRoom)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return r, m
}

func roomBlobs(t *testing.T, s *Store) []string {
	t.Helper()
	ents, err := os.ReadDir(s.abs("blobs/" + testRoom))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return out
}

func TestARequestThatExpiresWhileItsBytesArePlacedIsRefusedByThePublication(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	sf := stagedSend(t, s, "q_"+strings.Repeat("6", 32), "copied while the clock runs out", t0)
	r0, m0 := usageOf(t, s)
	reads := 0
	sf.Clock = func() time.Time {
		reads++
		if reads == 1 {
			return t0
		}
		return t0.Add(core.StagingLife)
	}
	built := false
	_, err := s.WriteWithFiles(context.Background(), t0, sf, core.Manifest{}, func(*Reader) (*core.VerifiedRecord, error) {
		built = true
		return nil, errors.New("not reached")
	})
	if !errors.Is(err, ErrSendExpired) || built || reads != 2 {
		t.Fatalf("expired inside the publication: %v, built %v, clock read %d times", err, built, reads)
	}
	if left := roomBlobs(t, s); len(left) != 0 {
		t.Errorf("blobs left on disk: %v", left)
	}
	if r, m := usageOf(t, s); r != r0 || m != m0 {
		t.Errorf("usage %d, %d, want %d, %d", r, m, r0, m0)
	}
}

func TestAStartLeavesAndCountsNearMissesOfTheNamesA2p2Generates(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	dir := s.abs(stageDirRel("q_" + strings.Repeat("7", 32)))
	hex24 := strings.Repeat("0123456789abcdef", 2)[:24]
	ours := []string{"0", tmpPrefix + hex24}
	near := []string{
		tmpPrefix + hex24[:23],
		tmpPrefix + hex24 + "f",
		tmpPrefix + "FEDCBA9876543210FEDCBA98",
		".a2p2-tmq-" + hex24,
		"a2p2-tmp-" + hex24,
		tmpPrefix + hex24 + ".bak",
		tmpPrefix + hex24[:22] + "g0",
		strings.TrimSuffix(tmpPrefix, "-") + hex24,
	}
	if err := os.MkdirAll(filepath.Join(dir, "kept-dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, n := range append(append([]string{}, ours...), near...) {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if !stagingName(tmpName()) {
		t.Fatal("a name the generator makes is not recognised")
	}
	if err := s.ReconcileFiles(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, n := range ours {
		if exists(filepath.Join(dir, n)) {
			t.Errorf("a start left %q, a name a2p2 generates", n)
		}
	}
	for _, n := range append(near, "kept-dir") {
		if !exists(filepath.Join(dir, n)) {
			t.Errorf("a start removed %q, a name a2p2 does not generate", n)
		}
	}

	if got, want := s.UnknownFiles(), int64(len(near)+2); got != want {
		t.Errorf("unknown files = %d, want %d", got, want)
	}
}

func TestBlobsRemovedWhereADirectoryCannotBeSyncedStopCountingAtOnce(t *testing.T) {
	for _, durable := range []bool{true, false} {
		was := dirSyncDurable
		dirSyncDurable = durable
		s, _ := openTest(t)
		sf := stagedSend(t, s, "q_"+strings.Repeat("3", 32), "bytes put in place, then undone", t0)
		r0, m0 := usageOf(t, s)
		_, err := s.WriteWithFiles(context.Background(), t0, sf, core.Manifest{}, func(*Reader) (*core.VerifiedRecord, error) {
			return nil, errors.New("the record cannot be built (test)")
		})
		if err == nil {
			t.Fatal("a publication whose record cannot be built succeeded")
		}
		if left := roomBlobs(t, s); len(left) != 0 {
			t.Errorf("durable %v: blobs left on disk: %v", durable, left)
		}
		var unlinked int
		if err := s.db.QueryRow(`SELECT count(*) FROM file_trash WHERE kind = 'blob' AND unlinked = 1`).Scan(&unlinked); err != nil {
			t.Fatal(err)
		}
		if !durable && unlinked != 2 {
			t.Fatalf("%d blob removals marked unlinked, want 2: the Windows path was not taken", unlinked)
		}
		if r, m := usageOf(t, s); r != r0 || m != m0 {
			t.Errorf("durable %v: removed bytes still count: room %d, machine %d, want %d, %d", durable, r, m, r0, m0)
		}
		dirSyncDurable = was
	}
}

func TestFileStatusAcrossRooms(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	_, err := s.db.Exec(`
		INSERT INTO room_files VALUES ('a','keep',1), ('empty','off',0);
		INSERT INTO files VALUES ('a','x',10,'held'),('b','x',10,'held');
		INSERT INTO file_copies (room,msg,sha256,agent,path,state,size)
			VALUES ('a','m','x','agent','copy','ready',10);
		INSERT INTO file_parts VALUES ('a','m','y',20,3,0);
		INSERT INTO file_wants (room,msg,version,sha256,author,size,at,lapsed_at) VALUES
			('a','m','v','y','author',20,0,0), ('b','m','v','z','author',30,0,0),
			('b','m','v','old','author',40,0,1);
		INSERT INTO file_trash (path,at,kind,room,sha256,size,unlinked) VALUES
			('live',0,'blob','a','x',10,0), ('gone',0,'blob','b','gone',50,1),
			('queued',0,'blob','left','q',60,0);
		INSERT INTO requests (id,kind,room,node,name,role,action,history,seconds,created_at,state,draft)
			VALUES ('q','send_files','b','','','','',0,'',0,'pending',
			'{"files":[{"size":7},{"size":10,"kept":true}]}');`)
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]RoomFileStatus{
		"a":       {Mode: FilesKeep, Ask: true, Held: 10 + 10 + 20},
		"b":       {Mode: FilesCarry, Held: 10 + 30 + 7},
		"empty":   {Mode: FilesOff},
		"default": {Mode: FilesCarry},
	}
	const machine = 40 + 47 + 60
	err = s.View(context.Background(), func(rd *Reader) error {
		got := make(map[string]RoomFileStatus)
		for id := range want {
			got[id] = RoomFileStatus{}
		}
		total, err := rd.FileStatus(got)
		if err != nil {
			return err
		}
		if total != machine || len(got) != len(want) {
			t.Errorf("total %d, rooms %v, want %d and %v", total, got, machine, want)
		}
		for id, v := range want {
			r, m, err := rd.FileUsage(id)
			if err != nil {
				return err
			}
			if got[id] != v || r != v.Held || m != machine {
				t.Errorf("%s: status %+v, usage %d/%d, want %+v and machine %d", id, got[id], r, m, v, machine)
			}
		}
		r, m, err := rd.FileUsage("")
		if err != nil {
			return err
		}
		if r != machine || m != machine {
			t.Errorf("all rooms: usage %d/%d, want %d for both", r, m, machine)
		}
		total, err = rd.FileStatus(nil)
		if total != machine {
			t.Errorf("no rooms selected: total %d, want %d", total, machine)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestACopyIsNotPublishedWhenItsPermissionEndsWhileItIsWritten(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := context.Background()
	tf := newTestFiles(t, s, 1, "", "revoked copy")
	receive(t, s, tf.msg.ID(), tf.sha, tf.data, nil)

	calls := 0
	gate := func() Gate {
		return func(*Reader) (bool, error) { calls++; return calls == 1, nil }
	}
	_, err := s.PublishCopy(ctx, CopyReq{Room: testRoom, Msg: tf.msg.ID(), SHA384: tf.sha, Agent: "alice", Name: "a.txt",
		Size: int64(len(tf.data))}, gate, nil)
	if !errors.Is(err, ErrCopyRefused) || calls != 2 {
		t.Fatalf("publish: %v after %d asks", err, calls)
	}
	dir := filepath.Join(s.FileRoot(), "files", testRoom)
	ents, _ := os.ReadDir(dir)
	if len(ents) != 0 {
		t.Fatalf("left in the files directory: %v", ents)
	}
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM file_copies`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("copy rows %d %v", n, err)
	}
}

func TestStagingReservesTheBudgetBeforeCopying(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	s.SetFileBudgets(100, 0)
	ctx := context.Background()
	q1, q2 := "q_"+strings.Repeat("1", 32), "q_"+strings.Repeat("2", 32)
	if err := s.ReserveStaging(ctx, testRoom, q1, 60); err != nil {
		t.Fatal(err)
	}
	if err := s.ReserveStaging(ctx, testRoom, q2, 60); !errors.Is(err, ErrNoSpace) {
		t.Fatalf("the second reservation: %v", err)
	}
	s.ReleaseStaging(q1)
	if err := s.ReserveStaging(ctx, testRoom, q2, 60); err != nil {
		t.Fatalf("after the first ended: %v", err)
	}
}
