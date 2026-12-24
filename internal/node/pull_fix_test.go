package node

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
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

func TestAMessageWithdrawnBetweenBuildAndReleaseIsNotSent(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	id := a.send(room, "alice", "secret")
	fired := onDetail(a.x, b.id, func(room string) {
		if _, err := a.m.Withdraw(context.Background(), room, "alice", id); err != nil {
			t.Fatal(err)
		}
	})
	b.mustPull(room, a, PullOpts{})
	if *fired != 1 {
		t.Fatal("no data page was built")
	}
	if slices.Contains(net.pageText, id) {
		t.Fatal("the withdrawn text was released")
	}
	if h, ok := b.held(room, id); ok && h.Record.Body() != nil {
		t.Fatal("the peer holds the withdrawn text")
	}
}

func TestAnAuthorVoidedBetweenBuildAndReleaseIsNotSent(t *testing.T) {
	t.Parallel()
	al, bl, room := twoAdmins(t)
	net := newMemNet()
	a := newPNode(t, net, "a", al)
	d := newPNode(t, net, "d", newLNode(t, "d", al.clock))
	a.change(room, Change{Kind: core.EntryAdd, Target: d.id, Name: "dee", History: true})
	d.pin(room, al)
	d.pull(room, al)
	bl.pull(room, al)
	c := newLNode(t, "c", al.clock)
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "sea", History: true})
	c.pin(room, al)
	c.pull(room, al)
	c.register("carol")
	c.send(room, "carol", "from c")
	for _, r := range c.records(room) {
		a.take(r)
	}
	fired := onDetail(a.x, d.id, func(room string) {
		a.change(room, Change{Kind: core.EntryRemove, Target: c.id})
		bl.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "sea"})
		bl.change(room, Change{Kind: core.EntryRemove, Target: c.id})
		al.pull(room, bl)
		if slices.Contains(a.state(room).Admitted, c.id) {
			t.Fatal("c is still admitted")
		}
	})
	l := capture(net)
	_, _ = d.pullFrom(room, a, PullOpts{})
	if *fired != 1 {
		t.Fatal("no data page was built")
	}
	for _, resp := range l.resps {
		for _, w := range resp.Page {
			if r, err := core.ParseRecord(w); err != nil || r.Author() == c.id {
				t.Fatalf("a record of the voided author went out: %v", err)
			}
		}
	}
}

func TestALeaveAndRejoinBetweenBuildAndReleaseReleasesNothingOfTheOldGeneration(t *testing.T) {
	t.Parallel()
	a, b, _, room := pairWithHistory(t)
	id := a.send(room, "alice", "x")
	create := a.r.rooms[room].ents[a.r.rooms[room].createID].Wire()
	fired := onDetail(a.x, b.id, func(room string) {
		if err := a.r.Leave(context.Background(), room); err != nil {
			t.Fatal(err)
		}
		if _, err := a.r.PinRoom(context.Background(), create); err != nil {
			t.Fatal(err)
		}
	})
	_, err := b.pullFrom(room, a, PullOpts{})
	var pe *wire.PullError
	if *fired != 1 || !errors.As(err, &pe) || pe.Code != wire.CodeNotMember {
		t.Fatalf("pull: fired %d, %v", *fired, err)
	}
	if _, ok := b.held(room, id); ok {
		t.Fatal("a record built in the old generation was released")
	}
}

func junkNode(i int) string {
	return derive([]byte(fmt.Sprintf("junk node %d", i))).NodeID()
}

func TestARestoredServerPagesTheLogFromAMemberThenServesANewPeer(t *testing.T) {
	t.Parallel()
	clock := lclock()
	net := newMemNet()
	a := newPNode(t, net, "a", newLNode(t, "a", clock))
	s := newPNode(t, net, "s", newLNode(t, "s", clock))
	n := newPNode(t, net, "n", newLNode(t, "n", clock))
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: s.id, Name: "ess", History: true})
	s.pin(room, a.lnode)
	s.pull(room, a.lnode)
	for i := 0; i < 140; i++ {
		a.change(room, Change{Kind: core.EntryAdd, Target: junkNode(i), Name: "j", History: true})
		a.change(room, Change{Kind: core.EntryRemove, Target: junkNode(i)})
	}
	a.change(room, Change{Kind: core.EntryAdd, Target: n.id, Name: "en", History: true})
	n.pin(room, a.lnode)
	n.pull(room, a.lnode)

	var entries []int
	for i := 0; i < 4; i++ {
		_, err := n.pullFrom(room, s, PullOpts{})
		if !isNotMember(err) || len(net.heard) != i+1 {
			t.Fatalf("pull %d from the stale server: %v, %d requests in all", i, err, len(net.heard))
		}
		entries = append(entries, len(net.heard[i].Log.Entries))
	}
	if entries[1] != wire.MaxLogEntries || entries[2] != 0 || entries[3] != 0 {
		t.Fatalf("entries sent: %v", entries)
	}
	l := capture(net)
	s.mustPull(room, a, PullOpts{})
	more := 0
	for _, r := range l.resps {
		if r.Log.More {
			more++
		}
	}
	if more < 1 || !slices.Contains(s.state(room).Members, n.id) {
		t.Fatalf("the server did not page the log: %d cut responses, members %v", more, s.state(room).Members)
	}
	n.mustPull(room, s, PullOpts{})
}

func TestALogBatchIsCutByBytesAndContinued(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	for i := 0; i < 30; i++ {
		a.change(room, Change{Kind: core.EntryAdd, Target: junkNode(i), Name: "j", History: true})
	}
	maxResponseBytes := 64 << 10
	a.x.maxResponseBytes = maxResponseBytes
	b.x.maxResponseBytes = maxResponseBytes
	l := capture(net)
	b.mustPull(room, a, PullOpts{})
	cut := false
	for _, r := range l.resps {
		raw, _ := json.Marshal(r)
		if len(raw) > maxResponseBytes {
			t.Fatalf("response of %d bytes over the limit", len(raw))
		}
		cut = cut || r.Log.More
	}
	ah, _ := a.r.rooms[room].logHeads()
	bh, _ := b.r.rooms[room].logHeads()
	if !cut || !sameSet(ah, bh) {
		t.Fatalf("cut %v, heads %v and %v", cut, ah, bh)
	}
}

func TestAnAuthorWhoseDetailCannotFitIsSkippedAsTooLarge(t *testing.T) {
	a, b, _, room := pairWithHistory(t)
	for i := 0; i < 12; i++ {
		a.send(room, "alice", "x")
		a.restartP()
	}
	b.mustPull(room, a, PullOpts{})
	a.send(room, "alice", "y")
	defer func(v int) { maxRequestBytes = v }(maxRequestBytes)
	maxRequestBytes = 4*wireMargin + 500
	st, err := b.pullFrom(room, a, PullOpts{})
	if err != nil || st.TooLarge == 0 {
		t.Fatalf("pull: %+v %v", st, err)
	}
}

func TestABlockedStreamDoesNotHoldBackTheOthersInItsChunk(t *testing.T) {
	t.Parallel()
	clock, bclock := lclock(), lclock()
	net := newMemNet()
	a := newPNode(t, net, "a", newLNode(t, "a", clock))
	b := newPNode(t, net, "b", newLNode(t, "b", bclock))
	room := a.create("team")

	name := ""
	for i := 0; name == ""; i++ {
		seed := sha256.Sum256([]byte(fmt.Sprintf("rooms test c%d", i)))
		if derive(seed[:]).NodeID() < a.id {
			name = fmt.Sprintf("c%d", i)
		}
	}
	ahead := newLNode(t, name, clock)
	for _, n := range []*lnode{b.lnode, ahead} {
		a.change(room, Change{Kind: core.EntryAdd, Target: n.id, Name: "x", History: true})
	}
	for _, n := range []*lnode{b.lnode, ahead} {
		n.pin(room, a.lnode)
		n.pull(room, a.lnode)
	}
	a.register("alice")
	var ids []string
	for i := 0; i < 4; i++ {
		ids = append(ids, a.send(room, "alice", "now"))
	}
	*clock = clock.Add(30 * time.Hour)
	ahead.register("carol")
	ahead.send(room, "carol", "from the future")
	for _, r := range ahead.records(room) {
		if out := a.take(r); out != store.OutcomeStored {
			t.Fatalf("a takes %s: %s", r.ID(), out)
		}
	}
	a.x.pageLimit = 1
	st, err := b.pullFrom(room, a, PullOpts{})
	if err != nil {
		t.Fatalf("pull: %+v %v", st, err)
	}
	for _, id := range ids {
		if _, ok := b.held(room, id); !ok {
			t.Fatalf("a's stream was held back by the refused one: %+v", st)
		}
	}
}

func TestReachingTheRoundCapIsCountedNotAnError(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	a.send(room, "alice", "0")
	net.tamper = func(_, _ string, r *wire.PullResponse) {
		if r.Detail != nil {
			a.send(room, "alice", "more")
		}
	}
	st, err := b.pullFrom(room, a, PullOpts{})
	if err != nil || !st.Capped || st.Rounds != pullRoundsPerPull {
		t.Fatalf("pull: %+v %v", st, err)
	}
}

func TestAContinuationThatDoesNotAdvanceEndsQuietly(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	a.send(room, "alice", "x")
	b.mustPull(room, a, PullOpts{})
	a.send(room, "alice", "y")
	net.tamper = func(_, _ string, r *wire.PullResponse) {
		if r.Detail != nil {
			r.Page, r.More = nil, true
		}
	}
	st, err := b.pullFrom(room, a, PullOpts{})
	if err != nil || st.Stalled == 0 {
		t.Fatalf("pull: %+v %v", st, err)
	}
}

func TestAResponseThatDoesNotFitItsRequestIsRefusedBeforeAnythingIsApplied(t *testing.T) {
	t.Parallel()
	cases := map[string]func(q *wire.PullRequest, r *wire.PullResponse){
		"page without detail asked": func(q *wire.PullRequest, r *wire.PullResponse) {
			if q.Detail == nil {
				r.Page = append(r.Page, json.RawMessage(`{}`))
			}
		},
		"detail without detail asked": func(q *wire.PullRequest, r *wire.PullResponse) {
			if q.Detail == nil {
				r.Detail = map[string][]wire.StreamDetail{}
			}
		},
		"a sum that is not the digests' sum": func(q *wire.PullRequest, r *wire.PullResponse) {
			if q.Sum != "" && !r.Same {
				r.Sum = strings.Repeat("0", 96)
			}
		},
		"a same with log entries": func(q *wire.PullRequest, r *wire.PullResponse) {
			if q.Sum != "" && !r.Same {
				r.Same, r.Authors, r.Digests, r.Sum = true, nil, nil, ""
				r.Log.Entries = append(r.Log.Entries, json.RawMessage(`{}`))
			}
		},
		"detail of an author not asked": func(q *wire.PullRequest, r *wire.PullResponse) {
			if q.Detail != nil {
				r.Detail[junkNode(1)] = []wire.StreamDetail{}
			}
		},
		"malformed detail": func(q *wire.PullRequest, r *wire.PullResponse) {
			for a, d := range r.Detail {
				if len(d) > 0 {
					d[0].X = d[0].C + 1
					r.Detail[a] = d
				}
			}
		},
		"too large": func(q *wire.PullRequest, r *wire.PullResponse) {
			if q.Detail != nil {
				r.Peers = nil
				r.Log.Extra = nil
				big := strings.Repeat("a", wire.MaxResponseBytes)
				r.Page = append(r.Page, json.RawMessage(`"`+big+`"`))
			}
		},
	}
	for name, tamper := range cases {
		t.Run(name, func(t *testing.T) {
			a, b, net, room := pairWithHistory(t)
			id := a.send(room, "alice", "x")
			var q *wire.PullRequest
			net.lose = func(_, _ string, req *wire.PullRequest, _ *wire.PullResponse) bool { q = req; return false }
			net.tamper = func(_, _ string, r *wire.PullResponse) { tamper(q, r) }
			if _, err := b.pullFrom(room, a, PullOpts{}); err == nil {
				t.Fatal("accepted")
			}
			if _, ok := b.held(room, id); ok {
				t.Fatal("something of it was applied")
			}
		})
	}
}

func TestKnownPositionsAreNotedOnlyForAdmittedAuthors(t *testing.T) {
	t.Parallel()
	a, b, _, room := pairWithHistory(t)
	fake := junkNode(7)
	d := []wire.StreamDetail{{E: "0123456789abcdef", C: 9}}
	q := &wire.PullRequest{V: wire.PullVersion, Room: room, Snap: wire.Sum(map[string]string{fake: wire.Digest(d)}),
		Detail: map[string][]wire.StreamDetail{fake: d}}
	q.Log.Heads, q.Log.Extra = a.r.rooms[room].logHeads()
	if _, err := a.x.Serve(context.Background(), b.id, q); err != nil {
		t.Fatal(err)
	}
	if err := a.st.View(context.Background(), func(rd *store.Reader) error {
		ss, err := rd.Streams(room)
		for _, s := range ss {
			if s.Author == fake {
				t.Fatalf("a stream row for an author not admitted: %+v", s)
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRefusedRecordsAreNotStoredOnBothPaths(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	a.send(room, "alice", "x")
	b.send(room, "bob", "y")
	b.mustPull(room, a, PullOpts{})
	a.mustPull(room, b, PullOpts{})
	x2 := a.send(room, "alice", "x2")
	y2 := b.send(room, "bob", "y2")
	stripped := 0
	strip := func(ws []json.RawMessage) {
		stripped += len(ws)
		for i, w := range ws {
			var m map[string]any
			_ = json.Unmarshal(w, &m)

			sig := []byte(m["s"].(string))
			if sig[0] == 'A' {
				sig[0] = 'B'
			} else {
				sig[0] = 'A'
			}
			m["s"] = string(sig)
			ws[i], _ = json.Marshal(m)
		}
	}
	a.change(room, Change{Kind: core.EntryAdd, Target: junkNode(3), Name: "j", History: true})
	net.tamper = func(_, _ string, r *wire.PullResponse) { strip(r.Page); strip(r.Log.Entries) }
	_, _ = b.pullFrom(room, a, PullOpts{})
	if stripped < 2 {
		t.Fatalf("the response reached the requester with %d spoiled wires, want a page and an entry", stripped)
	}
	if _, ok := b.held(room, x2); ok {
		t.Fatal("a record whose signature does not verify was stored from a page")
	}
	if slices.Contains(b.state(room).Members, junkNode(3)) {
		t.Fatal("an entry whose signature does not verify admitted a machine")
	}
	net.tamper = nil
	a.x.atRelease = nil
	before := stripped
	b2 := &tamperLink{PullTransport: b.net.link(b.id), fn: func(q *wire.PullRequest) { strip(q.Offer) }}
	b.x.t = b2
	_, _ = b.pullFrom(room, a, PullOpts{Offer: true})
	if stripped == before {
		t.Fatal("the offer carried no record to spoil")
	}

	if _, ok := b.held(room, x2); !ok {
		t.Fatal("an untampered page of the same pull did not store the record")
	}
	if _, ok := a.held(room, y2); ok {
		t.Fatal("a record whose signature does not verify was stored from an offer")
	}
}

type tamperLink struct {
	wire.PullTransport
	fn func(*wire.PullRequest)
}

func (l *tamperLink) Pull(ctx context.Context, peer string, q *wire.PullRequest) (*wire.PullResponse, error) {
	c := *q
	c.Offer = slices.Clone(q.Offer)
	l.fn(&c)
	return l.PullTransport.Pull(ctx, peer, &c)
}

func TestACursorIsSeededOnlyWhenEveryHeadTheAdmissionNamesIsHeld(t *testing.T) {
	t.Parallel()
	a, b, room := twoAdmins(t)
	c := newLNode(t, "c", a.clock)
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "sea", History: true})
	c.pin(room, a)
	c.pull(room, a)
	b.pull(room, a)
	c.register("carol")
	recs := map[string]*core.VerifiedRecord{}
	c1 := c.send(room, "carol", "one")
	c2 := c.send(room, "carol", "two")
	for _, r := range c.records(room) {
		recs[r.ID()] = r
	}
	a.take(recs[c1])
	b.take(recs[c1])
	b.take(recs[c2])

	n := newLNode(t, "n", a.clock)
	a.change(room, Change{Kind: core.EntryAdd, Target: n.id, Name: "en"})
	b.change(room, Change{Kind: core.EntryAdd, Target: n.id, Name: "en"})
	a.pull(room, b)
	if from := a.state(room).Permissions[n.id].From[c.id]; len(from) != 2 {
		t.Fatalf("the admissions name %v of c", from)
	}
	n.pin(room, a)
	n.pull(room, a)
	n.register("nina")
	n.take(recs[c1])
	for _, cs := range cursors(t, n, "nina", room) {
		if cs.Author == c.id {
			t.Fatalf("seeded from some of the heads: %+v", cs)
		}
	}
	n.take(recs[c2])
	c3 := c.send(room, "carol", "three")
	for _, r := range c.records(room) {
		if r.ID() == c3 {
			n.take(r)
		}
	}
	var ids []string
	for _, e := range n.inbox(room, "nina") {
		ids = append(ids, e.ID)
	}
	if !slices.Equal(ids, []string{c3}) {
		t.Fatalf("inbox once every head is held: %v (c1 %s c2 %s c3 %s)", ids, c1, c2, c3)
	}
}

func TestAnOlderObservationNeverReplacesALaterOne(t *testing.T) {
	t.Parallel()
	a, b, _, room := pairWithHistory(t)
	ctx := context.Background()
	gen, _ := b.r.Gen(room)
	build := func() (prepared, *wire.PullResponse) {
		p, err := b.x.prepare(ctx, room, a.id, gen, nil, "", false, PullOpts{}, nil, &carried{sent: map[string]bool{}}, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := a.x.Serve(ctx, b.id, p.req)
		if err != nil {
			t.Fatal(err)
		}
		return p, resp
	}
	p1, r1 := build()
	b.tick()
	a.send(room, "alice", "between")
	p2, r2 := build()
	if _, err := b.x.apply(ctx, room, a.id, gen, p2, r2); err != nil {
		t.Fatal(err)
	}
	if _, err := b.x.apply(ctx, room, a.id, gen, p1, r1); err != nil {
		t.Fatal(err)
	}
	var obs []store.Observation
	if err := b.st.View(ctx, func(rd *store.Reader) (err error) {
		obs, err = rd.Observed(room, a.id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, o := range obs {
		if o.Author == a.id && (o.Digest != r2.Digests[a.id] || !o.At.Equal(p2.at)) {
			t.Fatalf("the older observation replaced the later: %+v", o)
		}
	}
}

func TestStreamDetailCarriesTheTextlessFloor(t *testing.T) {
	t.Parallel()
	d := streamDetail("e", 9, 0, []int64{1, 2, 3, 5, 7}, []int64{7})
	if d.X != 3 || !slices.Equal(d.NB, []int64{5, 7}) || !slices.Equal(d.W, []int64{7}) {
		t.Fatalf("detail: %+v", d)
	}
	if all := streamDetail("e", 4, 0, []int64{1, 2, 3, 4}, nil); all.X != 4 || all.NB != nil {
		t.Fatalf("fully textless: %+v", all)
	}
	if w := streamDetail("e", 4, 0, []int64{1, 2}, []int64{1}); w.X != 0 || !slices.Equal(w.NB, []int64{1, 2}) {
		t.Fatalf("wanted first: %+v", w)
	}

	for _, c := range []struct {
		floor        int64
		noBody, want []int64
		flat         []int64
	}{
		{3, []int64{5, 7}, []int64{7}, []int64{1, 2, 3, 5, 7}},
		{2, []int64{3, 4}, nil, []int64{1, 2, 3, 4}},
		{2, nil, []int64{1}, []int64{1, 2}},
		{4, []int64{6}, []int64{3, 6}, []int64{1, 2, 3, 4, 6}},
		{1, nil, nil, []int64{1}},
	} {
		got, flat := streamDetail("e", 9, c.floor, c.noBody, c.want), streamDetail("e", 9, 0, c.flat, c.want)
		if got.X != flat.X || !slices.Equal(got.NB, flat.NB) || !slices.Equal(got.W, flat.W) {
			t.Fatalf("floor %d: %+v, listed %+v", c.floor, got, flat)
		}
	}
	if got := wire.Digest([]wire.StreamDetail{d}); got != wire.Digest([]wire.StreamDetail{{E: "e", C: 9, X: 3, NB: []int64{5, 7}, W: []int64{7}}}) {
		t.Fatal("digest")
	}
	raw, _ := json.Marshal(wire.StreamDetail{E: "e", C: 1})
	if !strings.Contains(string(raw), `"x":0`) {
		t.Fatalf("x not always present: %s", raw)
	}
	for _, bad := range []wire.StreamDetail{{E: "e", C: 2, X: 3}, {E: "e", C: 5, X: 2, NB: []int64{2}}, {E: "e", C: 5, X: -1}} {
		if wire.CheckDetail([]wire.StreamDetail{bad}) == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}

func TestKnownGapForkedStreamsLookEqualAndGiveAWrongCopyReport(t *testing.T) {
	t.Parallel()
	clock := lclock()
	net := newMemNet()
	a1 := newLNode(t, "a", clock)
	room := a1.create("team")
	b := newPNode(t, net, "b", newLNode(t, "b", clock))
	c := newPNode(t, net, "c", newLNode(t, "c", clock))
	for _, n := range []*pnode{b, c} {
		a1.change(room, Change{Kind: core.EntryAdd, Target: n.id, Name: n.name, History: true})
	}
	for _, n := range []*pnode{b, c} {
		n.pin(room, a1)
		n.pull(room, a1)
	}
	a1.register("alice")
	x := a1.send(room, "alice", "branch one")
	for _, r := range a1.records(room) {
		if r.ID() != x {
			continue
		}
		b.take(r)
		f := r.Fields()
		f.Text = "branch two"
		fr, err := core.NewRecord(a1.key, f)
		if err != nil {
			t.Fatal(err)
		}
		v, err := fr.Verified(testKeys)
		if err != nil {
			t.Fatal(err)
		}
		c.take(v)
	}
	y := ""
	for _, r := range c.records(room) {
		if r.Author() == a1.id {
			y = r.ID()
		}
	}
	if y == "" || y == x {
		t.Fatal("no fork")
	}
	st := b.mustPull(room, c, PullOpts{})
	if _, ok := b.held(room, y); ok || st.Stored != 0 {
		t.Fatalf("the fork was exchanged: %+v", st)
	}
	f := func() core.RecordFields { h, _ := b.held(room, x); return h.Record.Fields() }()
	cs, err := copiesOf(b.st, room, a1.id, f)
	if err != nil || !slices.ContainsFunc(cs, func(cp store.Copy) bool { return cp.Peer == c.id }) {
		t.Fatalf("copies: %+v %v", cs, err)
	}
}

func copiesOf(st *store.Store, room, author string, f core.RecordFields) (cs []store.Copy, err error) {
	err = st.View(context.Background(), func(rd *store.Reader) error {
		cs, err = rd.Copies(room, author, f.Epoch, f.Seq)
		return err
	})
	return cs, err
}

func TestAWrongSameCannotMakeTheRequesterStoreOrDropAnything(t *testing.T) {
	t.Parallel()
	a, b, net, room := twoSynced(t)
	id := a.send(room, "alice", "new")
	before := len(b.records(room))
	net.tamper = func(_, _ string, r *wire.PullResponse) {
		if r.Authors != nil {
			r.Same, r.Authors, r.Digests, r.Sum, r.Log.Entries, r.Log.More = true, nil, nil, "", nil, false
		}
	}
	if _, err := b.pullFrom(room, a, PullOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.held(room, id); ok || len(b.records(room)) != before {
		t.Fatal("a wrong same changed what the requester holds")
	}
	net.tamper = nil
	b.mustPull(room, a, PullOpts{})
	if _, ok := b.held(room, id); !ok {
		t.Fatal("the next exchange did not repair it")
	}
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

func TestANewcomerAndAFullMemberAreIdleAfterOneFruitlessRound(t *testing.T) {
	t.Parallel()
	a, n, net, room := newcomerPair(t)
	n.mustPull(room, a, PullOpts{})
	n.mustPull(room, a, PullOpts{})
	a.mustPull(room, n, PullOpts{})
	for i := 0; i < 2; i++ {
		for _, c := range [][2]*pnode{{n, a}, {a, n}} {
			r0 := len(net.reqBytes)
			st := c[0].mustPull(room, c[1], PullOpts{Offer: true})
			if st.Requests != 1 || st.SeenSame != 1 {
				t.Fatalf("%s from %s, idle: %+v", c[0].name, c[1].name, st)
			}
			if i == 1 {
				t.Logf("%s from %s, idle: %d bytes up, %d down", c[0].name, c[1].name, net.reqBytes[r0], net.respBytes[r0])
			}
		}
	}
	id := a.send(room, "alice", "new on the server")
	if st := n.mustPull(room, a, PullOpts{}); st.SeenSame != 0 || st.Stored != 1 {
		t.Fatalf("after a new record on the server: %+v", st)
	}
	if _, ok := n.held(room, id); !ok {
		t.Fatal("not stored")
	}
	n.mustPull(room, a, PullOpts{})
	n.send(room, "nina", "new on the requester")
	l := capture(net)
	if st := n.mustPull(room, a, PullOpts{Offer: true}); st.SeenSame != 0 || l.reqs[0].Seen != "" {
		t.Fatalf("after a new record on the requester: %+v %+v", st, l.reqs[0])
	}
}

func TestAStaleSeenGetsTheDigestsAnswer(t *testing.T) {
	t.Parallel()
	a, n, net, room := newcomerPair(t)
	n.mustPull(room, a, PullOpts{})
	n.mustPull(room, a, PullOpts{})
	a.change(room, Change{Kind: core.EntryAdd, Target: junkNode(1), Name: "j", History: true})
	a.send(room, "alice", "a change on the server")
	l := capture(net)
	st := n.mustPull(room, a, PullOpts{})
	if l.reqs[0].Seen == "" || l.resps[0].Same || l.resps[0].Authors == nil || st.Stored != 1 {
		t.Fatalf("stale seen: %+v %+v %+v", st, l.reqs[0], l.resps[0])
	}
}

func TestTheThreeNotMemberRefusalsAreTheSameBytes(t *testing.T) {
	t.Parallel()
	a, b, _, room := pairWithHistory(t)
	c := newLNode(t, "c", a.clock)
	ctx := context.Background()
	q := func(room string) *wire.PullRequest {
		heads, _ := a.r.rooms[room].logHeads()
		return &wire.PullRequest{V: wire.PullVersion, Room: room, Sum: wire.Sum(nil), Log: wire.PullLog{Heads: heads}}
	}
	body := func(peer string, q *wire.PullRequest) string {
		_, err := a.x.Serve(ctx, peer, q)
		var pe *wire.PullError
		if !errors.As(err, &pe) || pe.Status != 403 {
			t.Fatalf("not refused: %v", err)
		}
		raw, _ := json.Marshal(pe)
		return string(raw)
	}
	unknown := q(room)
	unknown.Room = "r_" + strings.Repeat("e", 32)
	bodies := []string{body(b.id, unknown), body(c.id, q(room))}
	a.change(room, Change{Kind: core.EntryRemove, Target: b.id})
	bodies = append(bodies, body(b.id, q(room)))
	if bodies[0] != bodies[1] || bodies[1] != bodies[2] {
		t.Fatalf("bodies differ: %q", bodies)
	}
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

func TestAServerRestoredWithFewEntriesMissingIsHealedByOneResend(t *testing.T) {
	t.Parallel()
	clock := lclock()
	net := newMemNet()
	a := newPNode(t, net, "a", newLNode(t, "a", clock))
	s := newPNode(t, net, "s", newLNode(t, "s", clock))
	n := newPNode(t, net, "n", newLNode(t, "n", clock))
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: s.id, Name: "ess", History: true})
	s.pin(room, a.lnode)
	s.pull(room, a.lnode)
	old := snapshot(t, s)
	for i := 0; i < 10; i++ {
		a.change(room, Change{Kind: core.EntryAdd, Target: junkNode(i), Name: "j", History: true})
	}
	a.change(room, Change{Kind: core.EntryAdd, Target: n.id, Name: "en", History: true})
	n.pin(room, a.lnode)
	n.pull(room, a.lnode)
	s.pull(room, a.lnode)
	n.mustPull(room, s, PullOpts{})
	restoreFrom(t, s, old)
	_, err := n.pullFrom(room, s, PullOpts{})
	if !isNotMember(err) {
		t.Fatalf("first attempt: %v", err)
	}
	l := capture(net)
	if _, err := n.pullFrom(room, s, PullOpts{}); err != nil {
		t.Fatalf("the resend: %v", err)
	}
	if len(l.reqs[0].Log.Entries) < 11 {
		t.Fatalf("the resend carried %d entries", len(l.reqs[0].Log.Entries))
	}
}
