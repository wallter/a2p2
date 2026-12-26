package node

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/store"
	_ "modernc.org/sqlite"
)

// logged collects the log of a test that does not run beside others.
func logged(t *testing.T) *bytes.Buffer {
	var log bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &log
}

func TestAFullDiskIsSaidOnceAndIsNoFailureOfThePeer(t *testing.T) {
	log := logged(t)
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(context.Background())
		defer stop()
		net := newMemNet()
		clock := lclock()
		a := newPNode(t, net, "a", newLNode(t, "a", clock))
		b := newPNode(t, net, "b", newLNode(t, "b", clock))
		room := a.create("team")
		a.change(room, Change{Kind: "add", Target: b.id, Name: b.name, History: true})
		b.pin(room, a.lnode)
		b.pull(room, a.lnode)
		a.register("alice")
		b.register("bob")
		if err := b.st.LimitSize(true); err != nil {
			t.Fatal(err)
		}
		for range 30 {
			if _, err := a.m.Send(ctx, Draft{Room: room, Agent: "alice", Text: strings.Repeat("x", 15000)}); err != nil {
				t.Fatal(err)
			}
		}
		_, err := b.x.Pull(ctx, room, a.id, PullOpts{Offer: true})
		var f *store.Fault
		if !errors.As(err, &f) || f.Kind != store.FaultFull || strings.Contains(err.Error(), "savepoint") {
			t.Fatalf("the pull: %v", err)
		}
		sent := 0
		for err = nil; err == nil; sent++ {
			_, err = b.m.Send(ctx, Draft{Room: room, Agent: "bob", Text: strings.Repeat("y", 15000)})
		}
		ue, ok := AsUserError(err)
		if !ok || ue.CodeOf() != ErrorStorage || !strings.HasPrefix(ue.Msg, "the disk that holds "+f.Home+" is full. Free some space") {
			t.Fatalf("a send says %v", err)
		}
		if _, err := a.x.Pull(ctx, room, b.id, PullOpts{Offer: true}); err == nil {
			t.Fatal("b took an offer it cannot store")
		}

		s := NewScheduler(b.x, SchedOpts{})
		done := make(chan struct{})
		go func() { s.Run(ctx); close(done) }()
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		s.mu.Lock()
		ps := s.peers[[2]string{room, a.id}]
		s.mu.Unlock()
		if ps != nil && ps.fails > 0 {
			t.Errorf("%d failures counted against the peer", ps.fails)
		}
		if n := strings.Count(log.String(), "level="); n != 1 || !strings.Contains(log.String(), "is full") {
			t.Errorf("%d lines in the log:\n%s", n, log)
		}
		if n := len(b.records(room)); n >= sent {
			t.Fatalf("b holds %d records", n)
		}

		if err := b.st.LimitSize(false); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Second)
		synctest.Wait()
		if n := len(b.records(room)); n < 30 {
			t.Errorf("20 seconds after there is room, b holds %d of 30 and its own", n)
		}
		if f := b.st.Trouble(); f != nil {
			t.Errorf("the fault still stands: %v", f)
		}
		stop()
		<-done
	})
}

func TestAFaultOfTheDiskIsAnAlertAndInStatusUntilAWriteWorks(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := context.Background()
	if err := e.st.LimitSize(true); err != nil {
		t.Fatal(err)
	}
	e.s.TryStorage(ctx)
	as, err := e.s.Alerts(ctx, 0)
	if err != nil || len(as) != 1 || as[0].Kind != AlertStorage || as[0].Since.IsZero() || !strings.Contains(as[0].Text, "is full. Free some space on it") {
		t.Fatalf("alerts %+v %v", as, err)
	}
	if st, err := e.s.Status(ctx); err != nil || st.Storage == nil || st.Storage.Kind != store.FaultFull {
		t.Fatalf("status %+v %v", st.Storage, err)
	}
	if err := e.st.LimitSize(false); err != nil {
		t.Fatal(err)
	}
	e.s.TryStorage(ctx)
	if st, err := e.s.Status(ctx); err != nil || st.Storage != nil {
		t.Fatalf("it stands: %+v %v", st.Storage, err)
	}
}

func loadV02(t *testing.T) string {
	t.Helper()

	b := []byte(`CREATE TABLE meta (key TEXT PRIMARY KEY, value INTEGER NOT NULL);
CREATE TABLE messages (n INTEGER PRIMARY KEY AUTOINCREMENT, id TEXT NOT NULL);
PRAGMA user_version = 1;`)
	path := filepath.Join(t.TempDir(), "a2p2.db")
	db, err := sql.Open("sqlite", store.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(string(b)); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestADatabaseOfV02IsRefusedAtOpen(t *testing.T) {
	t.Parallel()

	path := loadV02(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := store.Open(path); err == nil {
		st.Close()
		t.Fatal("a database of 0.2 was opened")
	} else if !errors.Is(err, store.ErrOldDatabase) {
		t.Fatalf("open: %v", err)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Fatal("the old database was changed")
	}
}
