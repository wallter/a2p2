package node

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

func dataVersion(t *testing.T, db *sql.DB) (v int64) {
	t.Helper()
	if err := db.QueryRow("PRAGMA data_version").Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// The periodic work of the daemon: the file tick, the minute's scrub and
// pruning pass and the look at the setup permissions.
func periodic(t *testing.T, n *fnode) {
	t.Helper()
	ctx := context.Background()
	n.tickFiles()
	_, settled := n.r.SettleNetwork(ctx)
	for _, err := range []error{n.m.Scrub(ctx), n.m.Prune(ctx), settled, n.r.DecideAllowed(ctx)} {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestAnIdleMachineMakesNoCommitAndSignalsNoChange(t *testing.T) {
	t.Parallel()
	clock := lclock()
	net := newMemNet()
	n := newFNode(t, net, newMemFiles(net), "a", clock)
	var room string
	for _, label := range []string{"one", "two", "three"} {
		room = n.create(label)
	}
	n.register("alice")
	n.sendFiles(room, "alice", "a file", writeSource(t, "x.txt", "kept while the text lives"))
	n.invite(room, RoleMember, false)
	periodic(t, n)

	db, err := sql.Open("sqlite", store.FileURI(n.path)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	before, changes, inbox := dataVersion(t, db), n.st.Changes(), n.st.InboxChanges()
	for i := range 5 {
		*clock = clock.Add(time.Minute)
		periodic(t, n)
		if v := dataVersion(t, db); v != before {
			t.Fatalf("tick %d committed: data_version %d, was %d", i, v, before)
		}
		if c, b := n.st.Changes(), n.st.InboxChanges(); c != changes || b != inbox {
			t.Fatalf("tick %d signalled a change: changes %d (was %d), inbox %d (was %d)", i, c, changes, b, inbox)
		}
	}

	// What falls due still goes, at the same time, and an inbox hears of it.
	*clock = clock.Add(store.Retention)
	periodic(t, n)
	if n.st.InboxChanges() == inbox {
		t.Fatal("text past retention expired without a signal")
	}
	var texts int
	if err := db.QueryRow(`SELECT count(*) FROM records WHERE kind = 'message' AND body IS NOT NULL`).Scan(&texts); err != nil || texts != 0 {
		t.Fatalf("%d texts are kept past retention: %v", texts, err)
	}
}
