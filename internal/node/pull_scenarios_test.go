package node

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/model/delivery"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func runPull(t *testing.T, founders, later map[delivery.MachineID][]string, ops ...op) *harness {
	t.Helper()
	h := newPullHarness(t, founders, later)
	for _, o := range ops {
		h = h.apply(o)
	}
	t.Cleanup(h.close)
	return h
}

func threeFounders() map[delivery.MachineID][]string {
	return map[delivery.MachineID][]string{"M": {"alice"}, "P": {"pat"}, "Q": {"quinn"}}
}

func heldText(h *harness, m delivery.MachineID, i int) (string, bool) {
	h.t.Helper()
	got, ok := h.all(h.sims[m])[h.writes[i].impl]
	if !ok {
		return "", false
	}
	return got.Record.Fields().Text, true
}

func writesOf(h *harness, kind core.Kind) []int {
	var out []int
	for i, w := range h.writes {
		if w.kind == kind {
			out = append(out, i)
		}
	}
	return out
}

func sleep(m delivery.MachineID) op { return op{kind: opSleep, machine: m} }
func wake(m delivery.MachineID) op  { return op{kind: opWake, machine: m} }
func pullOp(m, s delivery.MachineID, flags int) op {
	return op{kind: opPull, machine: m, server: s, n: flags}
}

func TestReaderAwayThirtyOneDaysGetsExpiredNoticesThroughRelayThenContinues(t *testing.T) {
	t.Parallel()
	author, relay, net, room := pairWithHistory(t)
	reader := newPNode(t, net, "c", newLNode(t, "c", author.clock))
	author.change(room, Change{Kind: core.EntryAdd, Target: reader.id, Name: "reader", History: true})
	reader.pin(room, author.lnode)
	reader.mustPull(room, author, PullOpts{})
	reader.register("carol")

	// Mail that names the reader: a room-wide post would have lapsed (D201).
	brief := func(text string) string {
		t.Helper()
		s, err := author.m.Send(t.Context(), Draft{Room: room, Agent: "alice", Text: text,
			To: []core.Addressee{{Node: reader.id, Agent: "carol"}, {Node: relay.id, Agent: "bob"}}})
		if err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	first, second := brief("old one"), brief("old two")
	relay.mustPull(room, author, PullOpts{})
	wantKinds(t, relay.inbox(room, "bob"), "message:old one", "message:old two")

	*author.clock = author.clock.Add(31 * 24 * time.Hour)
	if err := relay.m.Prune(t.Context()); err != nil {
		t.Fatal(err)
	}
	fresh := author.send(room, "alice", "new")
	relay.mustPull(room, author, PullOpts{})
	reader.mustPull(room, relay, PullOpts{})
	page := reader.inbox(room, "carol")
	wantKinds(t, page, "expired:", "expired:", "message:new")
	if got := ids(page); !slices.Equal(got, []string{first, second, fresh}) {
		t.Fatalf("unexpected message IDs: %v", got)
	}
	checkStubs := func() {
		t.Helper()
		for _, id := range []string{first, second} {
			if h, ok := reader.held(room, id); !ok || h.Reason != store.ReasonExpired || h.Record.Body() != nil {
				t.Fatalf("expected an expired stub for %s, held=%v reason=%s", id, ok, h.Reason)
			}
		}
	}
	checkStubs()
	var reads []store.Read
	for _, e := range page {
		reads = append(reads, store.Read{Key: e.Key, Version: e.Version})
	}
	results, err := reader.m.Seen(t.Context(), room, "carol", reads)
	if err != nil || len(results) != len(reads) {
		t.Fatalf("confirm: %v %v", results, err)
	}
	for _, result := range results {
		if !result.Confirmed {
			t.Fatalf("confirmation refused: %+v", result)
		}
	}
	reader.restartP()
	author.send(room, "alice", "next")
	reader.mustPull(room, author, PullOpts{})
	wantKinds(t, reader.inbox(room, "carol"), "message:next")
	checkStubs()
}

func TestRemovedMachinesRecordPulledFromThirdMachineIsAcceptedAndMarked(t *testing.T) {
	t.Parallel()
	a, relay, net, room := pairWithHistory(t)
	c := newPNode(t, net, "c", newLNode(t, "c", a.clock))
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "c", History: true})
	c.pin(room, a.lnode)
	c.mustPull(room, a, PullOpts{})
	relay.mustPull(room, a, PullOpts{})
	a.register("alice")
	c.register("charlie")

	msgID := c.send(room, "charlie", "before removal")
	relay.mustPull(room, c, PullOpts{})
	a.change(room, Change{Kind: core.EntryRemove, Target: c.id})
	relay.mustPull(room, a, PullOpts{})
	a.mustPull(room, relay, PullOpts{})

	es := a.inbox(room, "alice")
	if len(es) != 1 || es[0].ID != msgID || !es[0].AuthorRemoved || es[0].Text != "before removal" {
		t.Fatalf("removed author's relayed record = %+v", es)
	}
}

func TestRelayCarriesAMessageAndItsHandledReportBetweenAnAuthorAndAReaderNeverAwakeTogether(t *testing.T) {
	t.Parallel()
	h := runPull(t, threeFounders(), nil,
		sleep("Q"),
		op{kind: opSend, machine: "P", agent: "pat", ask: true},
		pullOp("M", "P", 0),
		sleep("P"),
		wake("Q"),
		pullOp("Q", "M", 0),
		op{kind: opSeenAll, machine: "Q", agent: "quinn"},
		op{kind: opHandled, machine: "Q", agent: "quinn", target: -1},
		pullOp("M", "Q", 0),
		sleep("Q"),
		wake("P"),
		pullOp("P", "M", 0),
	)
	if text, ok := heldText(h, "Q", 0); !ok || text == "" {
		t.Fatalf("the reader holds the question: %q %v", text, ok)
	}
	hs := writesOf(h, core.KindHandled)
	if len(hs) != 1 {
		t.Fatalf("handled reports written: %d", len(hs))
	}
	if _, ok := heldText(h, "P", hs[0]); !ok {
		t.Fatal("the author does not hold the handled report")
	}
}

func TestTwoMachinesNeverAwakeTogetherExchangeMessagesThroughOffersToARelay(t *testing.T) {
	t.Parallel()
	h := runPull(t, threeFounders(), nil,
		sleep("Q"),
		op{kind: opSend, machine: "P", agent: "pat"},
		pullOp("P", "M", pullOffer),
		sleep("P"),
		wake("Q"),
		op{kind: opSend, machine: "Q", agent: "quinn"},
		pullOp("Q", "M", pullOffer),
		sleep("Q"),
		wake("P"),
		pullOp("P", "M", 0),
	)
	if text, ok := heldText(h, "Q", 0); !ok || text == "" {
		t.Fatalf("Q holds P's message: %q %v", text, ok)
	}
	if text, ok := heldText(h, "P", 1); !ok || text == "" {
		t.Fatalf("P holds Q's message: %q %v", text, ok)
	}
}

func TestSwitchingSourcesPastAHoleFillsTheStream(t *testing.T) {
	t.Parallel()
	sendM := op{kind: opSend, machine: "M", agent: "alice"}
	h := runPull(t, threeFounders(), nil,
		sendM, sendM, sendM,
		pullOp("P", "M", 0),
		op{kind: opWithhold, machine: "M", target: 1},
		pullOp("Q", "M", 0),
	)
	if _, ok := heldText(h, "Q", 0); !ok {
		t.Fatal("Q lacks the record before the hole")
	}
	for _, i := range []int{1, 2} {
		if _, ok := heldText(h, "Q", i); ok {
			t.Fatalf("Q holds record %d past the hole", i)
		}
	}
	h = h.apply(pullOp("Q", "P", 0))
	for i := 0; i < 3; i++ {
		if text, ok := heldText(h, "Q", i); !ok || text == "" {
			t.Fatalf("after switching sources Q lacks %d: %q %v", i, text, ok)
		}
	}
}

func TestAMachineThatOnlyOpensRequestsConverges(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t, threeFounders(), nil)
	t.Cleanup(func() { h.close() })
	h.px.noInbound["Q"] = true
	h.w.Machine("Q").NoInbound = true
	for _, o := range []op{
		op{kind: opSend, machine: "Q", agent: "quinn"},
		pullOp("M", "Q", 0),
		op{kind: opSend, machine: "M", agent: "alice"},
		pullOp("Q", "M", pullOffer),
		op{kind: opSend, machine: "P", agent: "pat"},
		pullOp("P", "M", pullOffer),
		pullOp("Q", "M", 0),
	} {
		h = h.apply(o)
	}
	if h.px.c.failed != 1 {
		t.Fatalf("pulls refused: %d, want 1", h.px.c.failed)
	}
	for _, m := range []delivery.MachineID{"M", "P", "Q"} {
		for i := 0; i < 3; i++ {
			if text, ok := heldText(h, m, i); !ok || text == "" {
				t.Fatalf("%s lacks record %d", m, i)
			}
		}
	}
}

func TestARemovedMachineIsRefused(t *testing.T) {
	t.Parallel()
	h := runPull(t, threeFounders(), nil,
		op{kind: opRemove, machine: "P"},
		op{kind: opSend, machine: "M", agent: "alice"},
		pullOp("P", "M", pullOffer),
	)
	if h.px.c.failed != 1 {
		t.Fatalf("refused: %d", h.px.c.failed)
	}
	if _, ok := heldText(h, "P", 0); ok {
		t.Fatal("the removed machine was given a record")
	}
	_, err := h.sims["P"].x.Pull(context.Background(), diffRoom, h.sims["M"].m.ID, PullOpts{})
	var pe *wire.PullError
	if !errors.As(err, &pe) || pe.Status != 403 || pe.Code != wire.CodeNotMember {
		t.Fatalf("refusal: %v", err)
	}
}

func TestAHeldResponseIsNotReleasedToAPeerRemovedWhileItWaited(t *testing.T) {
	t.Parallel()
	w := delivery.NewWorld()
	w.AddMachine("A", "alice")
	w.AddMachine("B", "bob")
	if _, err := w.Send("A", "alice", delivery.Msg{Body: "x"}); err != nil {
		t.Fatal(err)
	}
	hd, err := w.Hold("B", "A", delivery.PullOpt{})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Remove("B", "A"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Release(hd); !errors.Is(err, delivery.ErrNotAllow) {
		t.Fatalf("model release: %v", err)
	}

	clock := lclock()
	net := newMemNet()
	a := newPNode(t, net, "a", newLNode(t, "a", clock))
	b := newPNode(t, net, "b", newLNode(t, "b", clock))
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	b.pin(room, a.lnode)
	a.register("alice")
	id := a.send(room, "alice", "x")
	released := 0
	a.x.atRelease = func(r, peer string, q *wire.PullRequest) {
		if peer == b.id && q.Detail != nil && released == 0 {
			released++
			a.change(r, Change{Kind: core.EntryRemove, Target: b.id})
		}
	}
	_, err = b.pullFrom(room, a, PullOpts{})
	var pe *wire.PullError
	if !errors.As(err, &pe) || pe.Code != wire.CodeNotMember {
		t.Fatalf("pull: %v", err)
	}
	if _, ok := b.held(room, id); ok {
		t.Fatal("the removed peer was given the record")
	}
}

func TestANewcomerWithoutHistoryIsNeverGivenEarlierTextIncludingThroughAnOffer(t *testing.T) {
	t.Parallel()
	later := map[delivery.MachineID][]string{"N": {"nina"}}
	h := runPull(t, threeFounders(), later,
		op{kind: opSend, machine: "M", agent: "alice"},
		op{kind: opSend, machine: "P", agent: "pat"},
		pullOp("M", "P", 0),
		op{kind: opAdmit, machine: "N", n: 0},
		pullOp("P", "M", 0),
		pullOp("N", "M", 0),
		pullOp("P", "N", pullOffer),
		pullOp("N", "P", pullOffer),
	)
	ns := h.sims["N"]
	before := map[string]bool{h.writes[0].impl: true, h.writes[1].impl: true}
	for id := range before {
		got, ok := h.all(ns)[id]
		if !ok {
			t.Fatalf("N lacks the header of %s", h.id(id))
		}
		if got.Record.Body() != nil || got.Reason != store.ReasonNotAdmitted {
			t.Fatalf("N holds earlier text: %+v", got)
		}
	}

	t.Cleanup(func() { h.close() })
	h = h.apply(op{kind: opSend, machine: "P", agent: "pat"})
	h.px.net.pageText, h.px.net.offerText = nil, nil
	h = h.apply(pullOp("P", "N", pullOffer))
	if !slices.Contains(h.px.net.offerText, h.writes[2].impl) {
		t.Fatalf("the later message was not offered with text: %v", h.px.net.offerText)
	}
	for _, id := range append(h.px.net.offerText, h.px.net.pageText...) {
		if before[id] {
			t.Fatalf("earlier text sent to N: %s", h.id(id))
		}
	}
	if text, ok := heldText(h, "N", 2); !ok || text == "" {
		t.Fatalf("N lacks the later text: %q %v", text, ok)
	}
}

func TestARelayThatAltersOrStripsTextIsNotBelieved(t *testing.T) {
	t.Parallel()
	clock := lclock()
	net := newMemNet()
	a := newPNode(t, net, "a", newLNode(t, "a", clock))
	relay := newPNode(t, net, "r", newLNode(t, "r", clock))
	b := newPNode(t, net, "b", newLNode(t, "b", clock))
	room := a.create("team")
	for _, n := range []*pnode{relay, b} {
		a.change(room, Change{Kind: core.EntryAdd, Target: n.id, Name: n.name + "x", History: true})
	}
	for _, n := range []*pnode{relay, b} {
		n.pin(room, a.lnode)
		n.pull(room, a.lnode)
	}
	a.register("alice")
	b.register("bob")
	m1 := a.send(room, "alice", "one")
	relay.mustPull(room, a, PullOpts{})
	alter := true
	net.tamper = func(from, to string, resp *wire.PullResponse) {
		if to != relay.id {
			return
		}
		for i, w := range resp.Page {
			r, err := core.ParseRecord(w)
			if err != nil || r.Body() == nil {
				continue
			}
			var body []byte
			if alter {
				body = bytes.Replace(r.Body(), []byte("one"), []byte("onf"), 1)
			}
			resp.Page[i] = wireOf(r.Header(), r.Sig(), body)
		}
	}
	st, err := b.pullFrom(room, relay, PullOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := b.held(room, m1); ok {
		t.Fatalf("an altered record was stored: %+v", st)
	}
	alter = false

	b.x.setSeen([2]string{room, relay.id}, nil)
	b.mustPull(room, relay, PullOpts{})
	if h, ok := b.held(room, m1); !ok || h.Reason != store.ReasonMissing {
		t.Fatalf("stripped record: %+v %v", h, ok)
	}
	if es := b.inbox(room, "bob"); len(es) != 0 {
		t.Fatalf("shown without its text: %+v", es)
	}
	net.tamper = nil
	if st := b.mustPull(room, a, PullOpts{}); st.Repaired != 1 {
		t.Fatalf("repair from the honest source: %+v", st)
	}
	if es := b.inbox(room, "bob"); len(es) != 1 || es[0].Text != "one" {
		t.Fatalf("bob after the repair: %+v", es)
	}
}

func wireOf(h, sig, body []byte) []byte {
	m := map[string]string{"h": base64.StdEncoding.EncodeToString(h), "s": base64.StdEncoding.EncodeToString(sig)}
	if len(body) > 0 {
		m["b"] = base64.StdEncoding.EncodeToString(body)
	}
	out, _ := json.Marshal(m)
	return out
}
