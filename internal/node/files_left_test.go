package node

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

func TestARoomLeftDuringAFetchEndsTheFetchWithAnAnswer(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	_, res := a.sendFiles(room, "alice", "with a file", writeSource(t, "x.txt", "left while fetching"))
	b.pullAll(room, a)
	b.tickFiles()
	b.inbox(room, "agent-b")
	var once sync.Once
	b.m.testHook = func(p string) error {
		if p == "files:downloaded" {
			once.Do(func() {
				if err := b.r.Leave(context.Background(), room); err != nil {
					t.Errorf("leave: %v", err)
				}
			})
		}
		return nil
	}
	t.Cleanup(func() { b.m.testHook = nil })
	r, err := b.fetch(room, "agent-b", res.Files[0].SHA384)
	if err == nil && r.State == "" {
		t.Fatalf("the fetch ended without a state or an error: %+v", r)
	}
	if r.State == FetchHere {
		t.Fatalf("a copy was made for a room that was left: %+v", r)
	}
}

func TestLeavingARoomDoesNotHoldTheRoomsLockWhileItsFilesAreDeleted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	a.sendFiles(room, "alice", "with files", writeSource(t, "x.txt", "left with its file"),
		writeSource(t, "y.txt", "a second file"), writeSource(t, "z.txt", "and a third"))
	held := make(chan bool, 1)
	a.m.testHook = func(p string) error {
		if p == "leave:trash" {
			ok := a.r.mu.TryLock()
			if ok {
				a.r.mu.Unlock()
			}
			held <- !ok
		}
		return nil
	}
	t.Cleanup(func() { a.m.testHook = nil })
	if err := a.r.Leave(ctx, room); err != nil {
		t.Fatal(err)
	}
	select {
	case h := <-held:
		if h {
			t.Fatal("the rooms lock was held while the room's files were deleted")
		}
	default:
		t.Fatal("the deletions did not run after the lock was released")
	}
	db, err := sql.Open("sqlite", store.FileURI(a.path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var n, done int
	if err := db.QueryRow(`SELECT count(*), coalesce(sum(unlinked), 0) FROM file_trash`).Scan(&n, &done); err != nil {
		t.Fatal(err)
	}
	if n-done != 0 || runtime.GOOS != "windows" && n != 0 {
		t.Fatalf("%d deletions still queued after Leave, %d of them done but not yet known durable", n, done)
	}
	q, err := db.Query(`SELECT path FROM file_trash`)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	for q.Next() {
		var rel string
		if err := q.Scan(&rel); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(filepath.Join(filepath.Dir(a.path), filepath.FromSlash(rel))); !os.IsNotExist(err) {
			t.Fatalf("%s is marked removed but is there: %v", rel, err)
		}
	}
	if err := q.Err(); err != nil {
		t.Fatal(err)
	}
}
