package node

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/store"
	_ "modernc.org/sqlite"
)

func TestConfirmRefusesARequestWhoseActionWouldNowBeDifferent(t *testing.T) {
	t.Parallel()
	a, b, room := twoAdmins(t)
	c, d := newLNode(t, "c", a.clock), newLNode(t, "d", a.clock)
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "sea"})
	b.pull(room, a)
	promote := a.propose(room, Change{Kind: core.EntryAdmin, Target: c.id})
	if promote.Action != ActionPromote || promote.Role != "admin" {
		t.Fatalf("recorded: %+v", promote)
	}
	admitAdmin := a.propose(room, Change{Kind: core.EntryAdmin, Target: d.id, Name: "dee", History: true})
	if admitAdmin.Action != ActionAdmitAdmin || !admitAdmin.History {
		t.Fatalf("recorded: %+v", admitAdmin)
	}
	b.change(room, Change{Kind: core.EntryRemove, Target: c.id})
	b.change(room, Change{Kind: core.EntryAdd, Target: d.id, Name: "dee"})
	a.pull(room, b)
	signs := a.r.signs
	for _, x := range []struct {
		q    store.Request
		want string
	}{{promote, ReasonActionMoved + ActionAdmitAdmin + " instead of " + ActionPromote},
		{admitAdmin, ReasonActionMoved + ActionPromote + " instead of " + ActionAdmitAdmin}} {
		got, err := a.r.Confirm(context.Background(), x.q.ID, true, ConfirmOpts{})
		if err != nil || got.State != store.RequestFailed || got.Reason != x.want {
			t.Fatalf("%s: %+v %v", x.q.Action, got, err)
		}
	}
	if a.r.signs != signs {
		t.Fatal("a changed request was signed")
	}

	e := newLNode(t, "e", a.clock)
	a.change(room, Change{Kind: core.EntryAdd, Target: e.id, Name: "eee"})
	a.change(room, Change{Kind: core.EntryAdmin, Target: e.id})
	b.pull(room, a)
	qs := b.requests(room)
	if len(qs) != 1 || qs[0].Action != ActionPromote || qs[0].Role != "admin" || qs[0].Seconds == "" {
		t.Fatalf("raised: %+v", qs)
	}
}

func TestConcurrentDecisionsOnOneRequestSignAtMostOnce(t *testing.T) {
	t.Parallel()
	for i := 0; i < 5; i++ {
		clock := lclock()
		a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
		room := a.create("team")
		q := a.propose(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee"})
		var wg sync.WaitGroup
		var mu sync.Mutex
		decided := 0
		for _, approve := range []bool{true, true, false} {
			wg.Add(1)
			go func(approve bool) {
				defer wg.Done()
				if c, err := a.r.Confirm(context.Background(), q.ID, approve, ConfirmOpts{}); err == nil && c.State != store.RequestFailed {
					mu.Lock()
					decided++
					mu.Unlock()
				}
			}(approve)
		}
		wg.Wait()
		ws, _ := a.r.Offer(room)
		if a.r.signs > 1 || decided != 1 || len(ws) != 1+a.r.signs {
			t.Fatalf("signs %d, decisions %d, entries %d", a.r.signs, decided, len(ws))
		}
	}
}

func TestRequestTextNamesTheFullFingerprintAndEachTerm(t *testing.T) {
	t.Parallel()
	node := strings.Repeat("c8a48e29", 8)
	fp := Fingerprint(node)
	if len(strings.Fields(fp)) != 16 || strings.ReplaceAll(fp, " ", "") != node {
		t.Fatalf("fingerprint %q", fp)
	}
	for _, tc := range []struct {
		q    store.Request
		want string
	}{
		{store.Request{Kind: "add", Action: ActionAdmitAdmin, Room: "r_1", Node: node, Name: "box", History: true},
			"add machine " + fp + " (" + display.Isolate("box") + ") to room " + display.Isolate("team") + " (r_1) as an admin, with earlier history"},
		{store.Request{Kind: "admin", Action: ActionAdmitAdmin, Room: "r_1", Node: node, Name: "box", History: true},
			"add machine " + fp + " (" + display.Isolate("box") + ") to room " + display.Isolate("team") + " (r_1) as an admin, with earlier history"},
		{store.Request{Kind: "add", Action: ActionAdmit, Room: "r_1", Node: node, Name: "box"},
			"add machine " + fp + " (" + display.Isolate("box") + ") to room " + display.Isolate("team") + " (r_1) as a member, without earlier history"},
		{store.Request{Kind: "admin", Action: ActionPromote, Room: "r_1", Node: node, Name: "box"},
			"make machine " + fp + " (" + display.Isolate("box") + "), a member of room " + display.Isolate("team") + " (r_1), an admin"},
		{store.Request{Kind: "remove", Action: ActionRemove, Room: "r_1", Node: node},
			"remove machine " + fp + " from room " + display.Isolate("team") + " (r_1)"},
	} {
		if got := requestText(tc.q, "team", nil); got != tc.want {
			t.Errorf("%s/%s:\n got %q\nwant %q", tc.q.Kind, tc.q.Action, got, tc.want)
		}
	}
}
