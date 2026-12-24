package daemon

import (
	"archive/tar"
	"bytes"
	"context"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func shortHome(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp(surfacetest.SockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "h")
}

func backupOf(t *testing.T, home string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "home.tar")
	size, err := Backup(context.Background(), home, file)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(file)
	if err != nil || st.Size() != size {
		t.Fatalf("%v %v, size %d", st, err, size)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("the backup has mode %o", st.Mode().Perm())
	}
	return file
}

// restored starts a daemon in a new home filled from the backup of was, on the
// address was had.
func restored(t *testing.T, file string, was *machine) *machine {
	t.Helper()
	node := was.node
	home := shortHome(t)
	got, err := Restore(context.Background(), home, file)
	if err != nil || got != node {
		t.Fatalf("restore: machine %q, want %q: %v", got, node, err)
	}
	for _, name := range []string{identityFile, databaseFile, configFile} {
		if st, err := os.Stat(filepath.Join(home, name)); err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v", name, st, err)
		}
	}
	m := &machine{t: t, home: home, ln: was.ln}
	m.start()
	t.Cleanup(m.stop)
	return m
}

func historyIDs(m *machine, agent, room string) (ids []string) {
	for _, e := range call[localapi.Entries](m, "history", localapi.HistoryReq{Agent: agent, Room: room}).Entries {
		ids = append(ids, e.ID)
	}
	return ids
}

func TestARestoredHomeHasTheSameRoomsAndMessagesAndWritesOnWithoutAFork(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("starts daemons")
	}
	a, b := newMachine(t, "alpha"), newMachine(t, "beta")
	room := call[localapi.Room](a, "room/create", localapi.RoomReq{Room: "team"}).ID
	ann := a.agent("ann")
	join(t, a, b, room, localapi.InviteReq{History: true}, false)
	bea := b.agent("bea")
	send := func(m *machine, from, to, text string) string {
		id := call[localapi.SendResp](m, "send", localapi.SendReq{Agent: from, Room: room, Text: text, To: []string{to}}).ID
		return id
	}
	before := send(a, ann, bea, "before the backup")
	inboxWait(b, bea)
	held := historyIDs(a, ann, room)
	file := backupOf(t, a.home)

	after := send(a, ann, bea, "after the backup")
	inboxWait(b, bea)
	a.stop()

	r := restored(t, file, a)
	if r.node != a.node {
		t.Fatalf("identity %s, want %s", r.node, a.node)
	}
	rooms := call[localapi.RoomsResp](r, "room/list", localapi.RoomListReq{Room: room}).Rooms
	if len(rooms) != 1 || len(rooms[0].Members) != 2 {
		t.Fatalf("rooms = %+v", rooms)
	}
	ann = r.agent("ann")
	if got := historyIDs(r, ann, room); len(got) < len(held) || !slices.Equal(got[:len(held)], held) || !slices.Contains(got, before) {
		t.Fatalf("history %v, want it to start with %v", got, held)
	}

	// It writes before it has heard from anybody: b holds a record it does not.
	fresh := send(r, ann, bea, "after the restore")
	if es := inboxWait(b, bea); len(es) != 1 || es[0].ID != fresh {
		t.Fatalf("beta got %+v", es)
	}
	eventually(t, "what was written after the backup to come back", func() bool { return slices.Contains(historyIDs(r, ann, room), after) })
	for _, m := range []*machine{r, b} {
		for _, room := range call[localapi.Status](m, "status", localapi.StatusReq{}).Rooms {
			if room.RecordForks != 0 {
				t.Fatalf("%s has forks: %+v", m.home, room)
			}
		}
	}
}

func TestABackupUnderConcurrentSendsHoldsWholeTransactions(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("starts daemons")
	}
	a := newMachineWith(t, "alpha", nil)
	call[localapi.Room](a, "room/create", localapi.RoomReq{Room: "team"})
	ann := a.agent("ann")
	stop, sent := make(chan struct{}), make(chan int)
	go func() {
		n := 0
		for ; ; n++ {
			select {
			case <-stop:
				sent <- n
				return
			default:
			}
			var out localapi.SendResp
			if err := a.c.Call(context.Background(), "send", localapi.SendReq{Agent: ann, Room: "team", Text: "busy"}, &out); err != nil {
				t.Error(err)
				sent <- n
				return
			}
		}
	}()
	eventually(t, "some messages", func() bool { return len(historyIDs(a, ann, "team")) > 5 })
	var files []string
	for range 3 {
		files = append(files, backupOf(t, a.home))
	}
	close(stop)
	t.Logf("sent %d while backing up", <-sent)
	for _, file := range files {
		home := shortHome(t)
		if _, err := Restore(context.Background(), home, file); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", store.FileURI(databasePath(home)))
		if err != nil {
			t.Fatal(err)
		}
		var res string
		var torn, records int
		if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&res); err != nil || res != "ok" {
			t.Fatal(res, err)
		}
		if err := db.QueryRow(`SELECT count(*) FROM streams s WHERE contig != (SELECT count(*) FROM records r
			WHERE r.room = s.room AND r.author = s.author AND r.epoch = s.epoch)`).Scan(&torn); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(`SELECT count(*) FROM records`).Scan(&records); err != nil {
			t.Fatal(err)
		}
		db.Close()
		if torn != 0 || records < 5 {
			t.Fatalf("%d torn streams, %d records", torn, records)
		}
	}
}

// entries returns the names in a backup, in order.
func entries(t *testing.T, file string) (names []string) {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for tr := tar.NewReader(f); ; {
		h, err := tr.Next()
		if err == io.EOF {
			return names
		} else if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
	}
}

func TestABackupTakesStoredFilesAndTheKeyLastAndNeverOverwrites(t *testing.T) {
	t.Parallel()
	a := newMachineWith(t, "alpha", nil)
	a.stop()
	for _, p := range []string{"blobs/r_x/aa", "blobs/r_x/part/m/bb", "blobs/r_x/.a2p2-tmp-1", "files/r_x/copy.txt", "daemon.log", "installs/claude.json"} {
		full := filepath.Join(a.home, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("bytes"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	file := backupOf(t, a.home)
	if got, want := entries(t, file), []string{databaseFile, configFile, "blobs/r_x/aa", identityFile}; !slices.Equal(got, want) {
		t.Fatalf("holds %v, want %v", got, want)
	}
	was, _ := os.ReadFile(file)
	if _, err := Backup(context.Background(), a.home, file); err == nil || !strings.Contains(err.Error(), "does not overwrite") {
		t.Fatalf("overwrote: %v", err)
	}
	if now, _ := os.ReadFile(file); !bytes.Equal(was, now) {
		t.Fatal("the backup changed")
	}
	if left, _ := filepath.Glob(filepath.Join(a.home, snapshotPrefix+"*")); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
	home := shortHome(t)
	if _, err := Restore(context.Background(), home, file); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(home, "blobs", "r_x", "aa")); err != nil || string(b) != "bytes" {
		t.Fatal(string(b), err)
	}
}

func TestARestoreRefusesAHomeInUseABrokenFileAndOtherNamesAndLeavesTheHomeEmpty(t *testing.T) {
	t.Parallel()
	a := newMachineWith(t, "alpha", nil)
	file := backupOf(t, a.home)
	ctx := context.Background()
	if _, err := Restore(ctx, a.home, file); err == nil || !strings.Contains(err.Error(), "a2p2 stop") {
		t.Fatalf("restored under a running daemon: %v", err)
	}
	a.stop()
	if _, err := Restore(ctx, a.home, file); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("restored over a home: %v", err)
	}

	whole, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var odd bytes.Buffer
	tw := tar.NewWriter(&odd)
	if err := tw.WriteHeader(&tar.Header{Name: "../outside", Mode: 0o600, Size: 1}); err != nil {
		t.Fatal(err)
	}
	tw.Write([]byte("x"))
	tw.Close()
	for name, b := range map[string][]byte{
		"cut in an entry":     whole[:len(whole)/2],
		"cut before the key":  whole[:bytes.Index(whole, []byte(identityFile+"\x00"))],
		"not a backup":        []byte("hello"),
		"a name from outside": odd.Bytes(),
	} {
		bad := filepath.Join(t.TempDir(), "bad.tar")
		if err := os.WriteFile(bad, b, 0o600); err != nil {
			t.Fatal(err)
		}
		home := shortHome(t)
		if _, err := Restore(ctx, home, bad); err == nil {
			t.Fatalf("%s: restored", name)
		}
		left, _ := filepath.Glob(filepath.Join(home, "*"))
		hidden, _ := filepath.Glob(filepath.Join(home, ".*"))
		if len(left) != 1 || filepath.Base(left[0]) != "lock" || len(hidden) != 0 {
			t.Fatalf("%s left %v %v", name, left, hidden)
		}
	}
}

func TestARestoredHomeOfAnOlderSchemaIsUpgradedAsUsualWithACopy(t *testing.T) {
	t.Parallel()
	a := newMachineWith(t, "alpha", nil)
	a.stop()
	text, err := os.ReadFile("../store/testdata/v27home.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"", "-wal", "-shm"} {
		os.Remove(databasePath(a.home) + p)
	}
	db, err := sql.Open("sqlite", store.FileURI(databasePath(a.home)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(text)); err != nil {
		t.Fatal(err)
	}
	db.Close()

	home := shortHome(t)
	if _, err := Restore(context.Background(), home, backupOf(t, a.home)); err != nil {
		t.Fatal(err)
	}
	if rep, err := InspectSchema(home); err != nil || rep.Status != "migration_required" {
		t.Fatalf("%+v %v", rep, err)
	}
	st, err := store.Open(databasePath(home))
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	says, ok := UpgradeCopy(home)
	if !ok || !strings.Contains(says, filepath.Join(home, "before-upgrade-27.db")) || !strings.Contains(says, "To go back") {
		t.Fatalf("%q %v", says, ok)
	}
}

func TestAGoodStartKeepsARecentUpgradeCopyAndRemovesAnOldOne(t *testing.T) {
	t.Parallel()
	a := newMachineWith(t, "alpha", nil)
	a.stop()
	file := filepath.Join(a.home, "before-upgrade-27.db")
	if err := os.WriteFile(file, []byte("copy"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.start()
	a.stop()
	if _, ok := UpgradeCopy(a.home); !ok {
		t.Fatal("a recent copy was removed")
	}
	old := time.Now().Add(-store.UpgradeCopyKeep - time.Hour)
	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}
	a.start()
	if _, ok := UpgradeCopy(a.home); ok {
		t.Fatal("an old copy was kept")
	}
}
