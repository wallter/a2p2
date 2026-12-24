package node

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func editLog(t *testing.T, n *lnode, fn func(db *sql.DB)) {
	t.Helper()
	n.st.Close()
	db, err := sql.Open("sqlite", store.FileURI(n.path))
	if err != nil {
		t.Fatal(err)
	}
	fn(db)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	n.open()
}

func exec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	res, err := db.Exec(q, args...)
	if err != nil {
		t.Fatal(err)
	}
	if k, _ := res.RowsAffected(); k != 1 {
		t.Fatalf("%s: %d rows", q, k)
	}
}

func TestAnEntryStoredBeforeAStricterRuleDoesNotStopTheDaemon(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	room := a.create("team")
	add := a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee"})
	other := a.create("other")

	rl := a.r.rooms[room]
	h := rl.ents[add.Entry].Header()
	lax := bytes.Replace(h, []byte(`"name":"bee"`), []byte(`"name":"b!ee"`), 1)
	if bytes.Equal(lax, h) {
		t.Fatalf("header has no name: %s", h)
	}
	sig, _ := a.key.Sign("a2p2 entry v3", lax)
	if _, err := core.EntryFromParts(lax, sig); err == nil {
		t.Fatal("today's rule accepts the name: the test proves nothing")
	}
	if _, err := core.StoredEntryFromParts(lax, sig); err != nil {
		t.Fatalf("lenient parse: %v", err)
	}
	editLog(t, a, func(db *sql.DB) {
		exec(t, db, `UPDATE log SET id = ?, bytes = ?, sig = ? WHERE room = ? AND id = ?`,
			core.EntryID(lax), lax, sig, room, add.Entry)
	})
	if q := a.r.Quarantined(); len(q) != 0 {
		t.Fatalf("set aside: %+v", q)
	}
	wantNodes(t, "members", a.state(room).Members, a.id, b.id)
	wantNodes(t, "members of the other room", a.state(other).Members, a.id)
}

func TestReplayAfterAReasonIsRewordedStillStarts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	room := a.create("team")
	add := a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee"})
	editLog(t, a, func(db *sql.DB) {
		exec(t, db, `UPDATE log SET reason = 'worded by an older version' WHERE room = ? AND id = ?`, room, add.Entry)
	})
	if q := a.r.Quarantined(); len(q) != 0 {
		t.Fatalf("set aside: %+v", q)
	}
	wantNodes(t, "members", a.state(room).Members, a.id, b.id)
	rows, err := a.st.Log(ctx, room)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.ID == add.Entry && row.Reason != "worded by an older version" {
			t.Fatalf("stored reason rewritten: %q", row.Reason)
		}
	}

	q := a.propose(room, Change{Kind: core.EntryRemove, Target: b.id})
	if c, err := a.r.Confirm(ctx, q.ID, true, ConfirmOpts{NotCaughtUpOK: true}); err != nil || c.State != store.RequestApproved {
		t.Fatalf("remove b: %+v %v", c, err)
	}
	wantNodes(t, "members", a.state(room).Members, a.id)
}

func TestARoomWhoseLogDoesNotReplayIsSetAsideAndTheOthersOpen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	bad := a.create("bad")
	add := a.change(bad, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee"})
	broken := a.create("broken")
	brokenCreate := a.r.rooms[broken].createID
	good := a.create("good")
	before, err := a.st.Log(ctx, bad)
	if err != nil {
		t.Fatal(err)
	}
	editLog(t, a, func(db *sql.DB) {
		exec(t, db, `UPDATE log SET state = 'refused' WHERE room = ? AND id = ?`, bad, add.Entry)
		exec(t, db, `UPDATE log SET sig = ? WHERE room = ? AND id = ?`, make([]byte, core.SignatureSize), broken, brokenCreate)
	})
	q := a.r.Quarantined()
	if len(q) != 2 || q[0].Room > q[1].Room {
		t.Fatalf("set aside: %+v", q)
	}
	for _, x := range q {
		switch x.Room {
		case bad:
			if x.Label != "bad" || !strings.Contains(x.Reason, "replay decided") {
				t.Fatalf("bad: %+v", x)
			}
		case broken:
			if !strings.Contains(x.Reason, "does not verify") {
				t.Fatalf("broken: %+v", x)
			}
		default:
			t.Fatalf("unexpected: %+v", x)
		}
	}
	if _, err := a.r.State(bad); err != ErrNoRoom {
		t.Fatalf("state of a set-aside room: %v", err)
	}
	if _, err := a.r.Offer(bad); err != ErrNoRoom {
		t.Fatalf("offer of a set-aside room: %v", err)
	}
	if _, err := a.r.Receive(ctx, bad, 0); err != ErrNoRoom {
		t.Fatalf("receive into a set-aside room: %v", err)
	}
	after, err := a.st.Log(ctx, bad)
	if err != nil || len(after) != len(before) {
		t.Fatalf("log of a set-aside room: %d rows, was %d (%v)", len(after), len(before), err)
	}

	a.change(good, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee"})
	wantNodes(t, "good members", a.state(good).Members, a.id, b.id)

	a.restart()
	if len(a.r.Quarantined()) != 2 {
		t.Fatal("not set aside after a restart")
	}
	if err := a.r.Leave(ctx, bad); err != nil {
		t.Fatal(err)
	}
	if q := a.r.Quarantined(); len(q) != 1 || q[0].Room != broken {
		t.Fatalf("after leaving: %+v", q)
	}
	a.restart()
	if q := a.r.Quarantined(); len(q) != 1 {
		t.Fatalf("after leaving and a restart: %+v", q)
	}
}

func TestStatusListsARoomSetAside(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	local := e.s.LocalRoom()
	e.st.Close()
	db, err := sql.Open("sqlite", store.FileURI(e.path))
	if err != nil {
		t.Fatal(err)
	}
	res, err := db.Exec(`UPDATE log SET sig = ? WHERE room = ? AND batch = 0`, make([]byte, core.SignatureSize), local)
	if err != nil {
		t.Fatal(err)
	}
	if k, _ := res.RowsAffected(); k != 1 {
		t.Fatalf("rows: %d", k)
	}
	db.Close()
	e.open()
	st, err := e.s.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Quarantined) != 1 || st.Quarantined[0].Room != local {
		t.Fatalf("status: %+v", st.Quarantined)
	}
	for _, r := range st.Rooms {
		if r.ID == local {
			t.Fatal("the local room set aside is listed as open")
		}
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

func quarantineBad(t *testing.T, n *lnode, room string) {
	t.Helper()
	create := n.r.rooms[room].createID
	editLog(t, n, func(db *sql.DB) {
		exec(t, db, `UPDATE log SET sig = ? WHERE room = ? AND id = ?`, make([]byte, core.SignatureSize), room, create)
	})
	if !n.r.isQuarantined(room) {
		t.Fatal("room not set aside")
	}
}

func TestAWriteToARoomSetAsideIsRefusedAndStoresNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := lclock()
	a := newLNode(t, "a", clock)
	a.register("alice")
	bad := a.create("bad")
	msg := a.send(bad, "alice", "before")
	quarantineBad(t, a, bad)
	before := len(a.records(bad))
	refused := func(what string, err error) {
		t.Helper()
		var ue *UserError
		if !errors.As(err, &ue) || ue.CodeOf() != ErrorNotAllowed || !strings.Contains(ue.Msg, QuarantineText) {
			t.Fatalf("%s into a room set aside: %v", what, err)
		}
	}
	_, err := a.m.Send(ctx, Draft{Room: bad, Agent: "alice", Text: "x"})
	refused("send", err)
	_, err = a.m.Replace(ctx, bad, "alice", msg, "y")
	refused("replace", err)
	_, err = a.m.Withdraw(ctx, bad, "alice", msg)
	refused("withdraw", err)
	_, err = a.m.Handled(ctx, bad, "alice", msg, "")
	refused("handled", err)
	if n := len(a.records(bad)); n != before {
		t.Fatalf("records in the room set aside: %d, was %d", n, before)
	}
	a.restart()
	a.restart()
	if n := len(a.records(bad)); n != before || !a.r.isQuarantined(bad) {
		t.Fatalf("after restarts: %d records, set aside %v", n, a.r.isQuarantined(bad))
	}
}

func TestASendWithFilesToARoomSetAsideIsRefused(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	quarantineBad(t, a.lnode, room)
	a.attachFiles()
	_, err := a.f.RequestSend(context.Background(), FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "x"},
		Files: []string{writeSource(t, "x.txt", "x")}})
	var ue *UserError
	if !errors.As(err, &ue) || !strings.Contains(ue.Msg, QuarantineText) {
		t.Fatalf("send with files into a room set aside: %v", err)
	}
	if n := len(a.requests(room)); n != 0 {
		t.Fatalf("requests stored: %d", n)
	}
}
