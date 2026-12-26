package node

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func pairWithHistory(t *testing.T) (a, b *pnode, net *memNet, room string) {
	t.Helper()
	clock := lclock()
	net = newMemNet()
	a = newPNode(t, net, "a", newLNode(t, "a", clock))
	b = newPNode(t, net, "b", newLNode(t, "b", clock))
	room = a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	b.pin(room, a.lnode)
	b.pull(room, a.lnode)
	a.register("alice")
	b.register("bob")
	return a, b, net, room
}

func newcomerPair(t *testing.T) (a, n *pnode, net *memNet, room string) {
	t.Helper()
	clock := lclock()
	net = newMemNet()
	a = newPNode(t, net, "a", newLNode(t, "a", clock))
	n = newPNode(t, net, "n", newLNode(t, "n", clock))
	room = a.create("team")
	a.register("alice")
	a.send(room, "alice", "before n")
	a.change(room, Change{Kind: core.EntryAdd, Target: n.id, Name: "en"})
	n.pin(room, a.lnode)
	n.pull(room, a.lnode)
	n.register("nina")
	return a, n, net, room
}

func snapshot(t *testing.T, n *pnode) string {
	t.Helper()
	n.st.Close()
	raw, err := os.ReadFile(n.path)
	if err != nil {
		t.Fatal(err)
	}
	copyPath := n.path + ".copy"
	if err := os.WriteFile(copyPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	n.restartP()
	return copyPath
}

func restoreFrom(t *testing.T, n *pnode, copyPath string) {
	t.Helper()
	n.st.Close()
	raw, err := os.ReadFile(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, sfx := range []string{"-wal", "-shm"} {
		_ = os.Remove(n.path + sfx)
	}
	if err := os.WriteFile(n.path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	n.restartP()
}

func pairWithClocks(t *testing.T) (a, b *pnode, net *memNet, room string, aclock, bclock *time.Time) {
	t.Helper()
	aclock, bclock = lclock(), lclock()
	net = newMemNet()
	a = newPNode(t, net, "a", newLNode(t, "a", aclock))
	b = newPNode(t, net, "b", newLNode(t, "b", bclock))
	room = a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	b.pin(room, a.lnode)
	b.pull(room, a.lnode)
	a.register("alice")
	b.register("bob")
	return a, b, net, room, aclock, bclock
}

func forgetLog(t *testing.T, n *pnode, room, peer string) {
	t.Helper()
	if _, err := n.st.Exchange(context.Background(), room, 0, func(tx *store.Tx) error {
		return tx.ForgetLog(room, peer)
	}); err != nil {
		t.Fatal(err)
	}
}

func observedOf(t *testing.T, n *pnode, room, peer string) (*store.PeerLog, []store.Observation) {
	t.Helper()
	var obs []store.Observation
	if err := n.st.View(context.Background(), func(rd *store.Reader) (err error) {
		obs, err = rd.Observed(room, peer)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	_, l := observedMap(obs)
	return l, obs
}

func onDetail(x *Exchange, peer string, fn func(room string)) *int {
	n := 0
	x.atRelease = func(room, p string, q *wire.PullRequest) {
		if p == peer && q.Detail != nil && n == 0 {
			n++
			fn(room)
		}
	}
	return &n
}
