package node

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

func TestWantsFitInsideTheAnswerSizeLimit(t *testing.T) {
	t.Parallel()
	ws := make([]wire.PullWant, core.MaxWants)
	for i := range ws {
		ws[i] = wire.PullWant{M: strings.Repeat("f", 64), V: strings.Repeat("f", 64), H: strings.Repeat("f", 96)}
	}
	if n := jsonSize(ws); n > core.MaxWants*wantBytes {
		t.Fatalf("%d wants take %d bytes, over the %d reserved", core.MaxWants, n, core.MaxWants*wantBytes)
	}
	f := &Files{}
	if got := f.wantsFor(t.Context(), "r", "p", wantBytes-1); got != nil {
		t.Fatal("wants in an answer with no room left")
	}
}

func TestARecordWithFilesIsStoredAndRelayedByteForByteByAnOldVersionNode(t *testing.T) {
	t.Parallel()
	clock := lclock()
	net := newMemNet()
	fn := newMemFiles(net)
	a := newFNode(t, net, fn, "a", clock)
	old := newPNode(t, net, "old", newLNode(t, "old", clock))
	c := newFNode(t, net, fn, "c", clock)
	room := a.create("team")
	for _, o := range []*lnode{old.lnode, c.lnode} {
		a.change(room, Change{Kind: core.EntryAdd, Target: o.id, Name: o.name, History: true})
	}
	for _, o := range []*lnode{old.lnode, c.lnode} {
		o.pin(room, a.lnode)
		o.pull(room, a.lnode)
		o.register("agent-" + o.name)
	}
	a.register("alice")
	msg, res := a.sendFiles(room, "alice", "relayed", writeSource(t, "r.txt", "relayed bytes"))
	old.mustPull(room, a.pnode, PullOpts{})
	net.down[a.id] = true
	c.mustPull(room, old, PullOpts{})
	wire := func(n *lnode) []byte {
		for _, r := range n.records(room) {
			if r.ID() == msg {
				return r.Wire()
			}
		}
		t.Fatalf("%s lacks %s", n.name, msg)
		return nil
	}
	if !bytes.Equal(wire(a.lnode), wire(old.lnode)) || !bytes.Equal(wire(a.lnode), wire(c.lnode)) {
		t.Fatal("the record changed on its way through the old node")
	}
	es := old.inbox(room, "agent-old")
	if i := slices.IndexFunc(es, func(e Entry) bool { return e.ID == msg }); i < 0 || es[i].Text != "relayed" {
		t.Fatalf("the old node does not show the text: %+v", es)
	}
	net.down[a.id] = false
	c.tickFiles()
	c.inbox(room, "agent-c")
	if r, err := c.fetch(room, "agent-c", res.Files[0].SHA384); err != nil || r.State != FetchHere {
		t.Fatalf("%+v %v", r, err)
	}
}
