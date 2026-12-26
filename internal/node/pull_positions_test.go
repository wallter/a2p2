package node

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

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

func TestSeenLastsAnHourAndOneGeneration(t *testing.T) {
	t.Parallel()
	a, n, _, room := newcomerPair(t)
	n.mustPull(room, a, PullOpts{})
	n.mustPull(room, a, PullOpts{})
	key := [2]string{room, a.id}
	gen, _ := n.r.Gen(room)
	if _, ok := n.x.seenOf(key, gen); !ok {
		t.Fatal("no seen after a clean fruitless round")
	}
	if _, ok := n.x.seenOf(key, gen+1); ok {
		t.Fatal("seen outlived its generation")
	}
	*n.clock = n.clock.Add(61 * time.Minute)
	if _, ok := n.x.seenOf(key, gen); ok {
		t.Fatal("seen outlived an hour")
	}
}

func TestAKnownPositionIsLoweredByTheSamePeersLaterReport(t *testing.T) {
	t.Parallel()
	a, b, _, room := pairWithHistory(t)
	b.send(room, "bob", "one")
	a.mustPull(room, b, PullOpts{})
	ctx := context.Background()
	var d []wire.StreamDetail
	if err := b.m.view(ctx, room, func(v *roomView) error {
		own, err := b.r.summarize(v, b.state(room))
		d = own.detailOf(b.id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	report := func(c int64) {
		dd := []wire.StreamDetail{{E: d[0].E, C: c, X: 0}}
		q := &wire.PullRequest{V: wire.PullVersion, Room: room, Snap: strings.Repeat("0", 96), Detail: map[string][]wire.StreamDetail{b.id: dd}}
		q.Log.Heads, q.Log.Extra = b.r.rooms[room].logHeads()
		if _, err := a.x.Serve(ctx, b.id, q); err != nil {
			t.Fatal(err)
		}
	}
	gap := func() bool {
		var known int64
		_ = a.st.View(ctx, func(rd *store.Reader) error {
			ss, err := rd.Streams(room)
			for _, s := range ss {
				if s.Author == b.id {
					known = s.Known - s.Contig
				}
			}
			return err
		})
		return known > 0
	}
	report(9)
	if !gap() {
		t.Fatal("no gap noted")
	}
	report(1)
	if gap() {
		t.Fatal("the gap outlived the peer's retraction")
	}
}
