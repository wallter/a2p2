package node

import (
	"database/sql"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

func setAsideWhile(t *testing.T, n *lnode, room string, fn func()) {
	t.Helper()
	create := n.r.rooms[room].createID
	var sig []byte
	editLog(t, n, func(db *sql.DB) {
		if err := db.QueryRow(`SELECT sig FROM log WHERE room = ? AND id = ?`, room, create).Scan(&sig); err != nil {
			t.Fatal(err)
		}
		exec(t, db, `UPDATE log SET sig = ? WHERE room = ? AND id = ?`, make([]byte, core.SignatureSize), room, create)
	})
	if !n.r.isQuarantined(room) {
		t.Fatal("room not set aside")
	}
	fn()
	editLog(t, n, func(db *sql.DB) {
		exec(t, db, `UPDATE log SET sig = ? WHERE room = ? AND id = ?`, sig, room, create)
	})
	if n.r.isQuarantined(room) {
		t.Fatal("room still set aside")
	}
}

func entryTexts(es []Entry) []string {
	var out []string
	for _, e := range es {
		out = append(out, e.Kind+":"+e.Text)
	}
	return out
}

func TestALabelRegisteredWhileItsRoomIsSetAsideDoesNotReadTheOldHistoryWhenItOpens(t *testing.T) {
	t.Parallel()
	a := newLNode(t, "a", lclock())
	a.register("alice")
	room := a.create("bad")
	for _, text := range []string{"old 1", "old 2", "old 3"} {
		a.send(room, "alice", text)
	}
	setAsideWhile(t, a, room, func() { a.register("late") })
	wantKinds(t, a.inbox(room, "late"))
	a.send(room, "alice", "new")
	wantKinds(t, a.inbox(room, "late"), "message:new")
}

func TestALabelRegisteredWhileARoomAdmittedWithoutHistoryIsSetAsideStartsAtTheEnd(t *testing.T) {
	t.Parallel()
	a, b, room := twoAdmins(t)
	a.register("alice")
	a.send(room, "alice", "before e")
	for _, r := range a.records(room) {
		b.take(r)
	}
	e := newLNode(t, "e", a.clock)
	b.change(room, Change{Kind: core.EntryAdd, Target: e.id, Name: "eee"})
	e.pin(room, b)
	e.pull(room, b)
	take := func() {
		for _, r := range a.records(room) {
			e.take(r)
		}
	}
	take()
	a.send(room, "alice", "after e")
	take()
	setAsideWhile(t, e, room, func() { e.register("late") })
	if es := e.inbox(room, "late"); len(es) != 0 {
		t.Fatalf("old history unread: %q", entryTexts(es))
	}
	a.send(room, "alice", "new")
	take()
	wantKinds(t, e.inbox(room, "late"), "message:new")
}
