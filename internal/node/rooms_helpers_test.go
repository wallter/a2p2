package node

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

func twoAdmins(t *testing.T) (a, b *lnode, room string) {
	t.Helper()
	clock := lclock()
	a, b = newLNode(t, "a", clock), newLNode(t, "b", clock)
	room = a.create("team")
	a.change(room, Change{Kind: core.EntryAdmin, Target: b.id, Name: "bee", History: true})
	b.pin(room, a)
	b.pull(room, a)
	return a, b, room
}

func logRows(t *testing.T, n *lnode, room string) []store.LogRow {
	t.Helper()
	rows, err := n.st.Log(context.Background(), room)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func cursors(t *testing.T, n *lnode, agent, room string) []store.Cursor {
	t.Helper()
	var cs []store.Cursor
	if err := n.st.View(context.Background(), func(rd *store.Reader) (err error) {
		cs, err = rd.Cursors(agent, room)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return cs
}

var (
	fakeMu    sync.Mutex
	fakeNodes = map[int]string{}
)

func fakeNode(i int) string {
	fakeMu.Lock()
	defer fakeMu.Unlock()
	if id, ok := fakeNodes[i]; ok {
		return id
	}
	id := derive([]byte(fmt.Sprintf("fake node %d", i))).NodeID()
	fakeNodes[i] = id
	return id
}

func flood(t *testing.T, b *lnode, room string, from, n int) []string {
	t.Helper()
	var out []string
	for i := from; i < from+n; i++ {
		got := b.change(room, Change{Kind: core.EntryAdmin, Target: fakeNode(i), Name: "x"})
		if got.Effect != EffectPending || got.Reason != members.ReasonNeedsSecond {
			t.Fatalf("flood entry %d: %+v", i, got)
		}
		out = append(out, got.Entry)
	}
	return out
}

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

func junkNode(i int) string {
	return derive([]byte(fmt.Sprintf("junk node %d", i))).NodeID()
}

func recordOf(t *testing.T, n *lnode, room, id string) *core.VerifiedRecord {
	t.Helper()
	for _, r := range n.records(room) {
		if r.ID() == id {
			return r
		}
	}
	t.Fatalf("no record %s", id)
	return nil
}
