package daemon

import (
	"archive/tar"
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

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

func TestARestoreThatDiedHalfwayIsUndoneByTheNext(t *testing.T) {
	t.Parallel()
	a := newMachineWith(t, "alpha", nil)
	a.stop()
	file := backupOf(t, a.home)
	// The database has moved in, the key has not.
	home := shortHome(t)
	if err := os.MkdirAll(filepath.Join(home, restorePrefix+"died"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(databasePath(home), []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	if node, err := Restore(context.Background(), home, file); err != nil || node != a.node {
		t.Fatal(node, err)
	}
	if left, _ := filepath.Glob(filepath.Join(home, restorePrefix+"*")); len(left) != 0 {
		t.Fatalf("left %v", left)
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
