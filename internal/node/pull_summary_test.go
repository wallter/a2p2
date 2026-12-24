package node

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

type exchangeLog struct {
	reqs  []*wire.PullRequest
	resps []*wire.PullResponse
}

func capture(net *memNet) *exchangeLog {
	l := &exchangeLog{}
	net.lose = func(_, _ string, q *wire.PullRequest, resp *wire.PullResponse) bool {
		l.reqs, l.resps = append(l.reqs, q), append(l.resps, resp)
		return false
	}
	return l
}

func twoSynced(t *testing.T) (a, b *pnode, net *memNet, room string) {
	clock := lclock()
	net = newMemNet()
	a = newPNode(t, net, "a", newLNode(t, "a", clock))
	b = newPNode(t, net, "b", newLNode(t, "b", clock))
	room = a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	b.pin(room, a.lnode)
	a.register("alice")
	b.register("bob")
	a.send(room, "alice", "hello")
	b.mustPull(room, a, PullOpts{})
	b.mustPull(room, a, PullOpts{})
	return a, b, net, room
}

func TestPullWithEqualSummariesSendsNothing(t *testing.T) {
	t.Parallel()
	a, b, net, room := twoSynced(t)
	l := capture(net)
	st := b.mustPull(room, a, PullOpts{Offer: true})
	if st.Requests != 1 || st.Rounds != 1 || st.Stored != 0 || st.Offered != 0 || st.Same != 1 || !st.Closed {
		t.Fatalf("stats: %+v", st)
	}
	q, r := l.reqs[0], l.resps[0]
	if q.Sum == "" || q.Detail != nil || len(q.Log.Entries) != 0 || len(q.Offer) != 0 {
		t.Fatalf("request: %+v", q)
	}
	if !r.Same || r.Authors != nil || r.Digests != nil || len(r.Page) != 0 || r.Detail != nil || len(r.Log.Entries) != 0 {
		t.Fatalf("response: %+v", r)
	}
	if up, down := net.reqBytes[len(net.reqBytes)-1], net.respBytes[len(net.respBytes)-1]; up > 300 || down > 200 {
		t.Fatalf("not small: %d and %d bytes", up, down)
	}
	t.Logf("idle pull of a two-machine room: request %d bytes, response %d bytes",
		net.reqBytes[len(net.reqBytes)-1], net.respBytes[len(net.respBytes)-1])
}

func TestPullDetailRoundAsksOnlyForTheAuthorsThatDiffer(t *testing.T) {
	t.Parallel()
	a, b, net, room := twoSynced(t)
	m := a.send(room, "alice", "again")
	l := capture(net)
	st := b.mustPull(room, a, PullOpts{})
	if st.Stored != 1 {
		t.Fatalf("stats: %+v", st)
	}
	if len(l.reqs) < 2 || l.reqs[0].Sum == "" || l.resps[0].Same || l.resps[0].Sum == "" || len(l.resps[0].Page) != 0 {
		t.Fatalf("opening: %+v %+v", l.reqs[0], l.resps[0])
	}
	q, r := l.reqs[1], l.resps[1]
	if len(q.Detail) != 1 || q.Detail[a.id] == nil || q.Snap != l.resps[0].Sum || q.Sum != "" {
		t.Fatalf("detail request: %+v", q)
	}
	if len(r.Page) != 1 || r.Detail[a.id] == nil {
		t.Fatalf("detail response: %+v", r)
	}
	if rec, err := core.ParseRecord(r.Page[0]); err != nil || rec.ID() != m {
		t.Fatalf("page: %v %v", rec, err)
	}
}

func TestPullWithMoreThanSixteenDifferingAuthorsSplitsTheDetail(t *testing.T) {
	t.Parallel()
	clock := lclock()
	net := newMemNet()
	a := newPNode(t, net, "a", newLNode(t, "a", clock))
	b := newPNode(t, net, "b", newLNode(t, "b", clock))
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	b.pin(room, a.lnode)
	b.register("bob")
	var ws []string
	for i := 0; i < 20; i++ {
		w := newLNode(t, fmt.Sprintf("w%02d", i), clock)
		ws = append(ws, w.id)
		a.change(room, Change{Kind: core.EntryAdd, Target: w.id, Name: fmt.Sprintf("w%02d", i), History: true})
		w.pin(room, a.lnode)
		w.pull(room, a.lnode)
		w.register("wes")
		w.send(room, "wes", "hi")
		for _, r := range w.records(room) {
			a.take(r)
		}
	}
	l := capture(net)
	st := b.mustPull(room, a, PullOpts{})
	if st.Stored != 20 {
		t.Fatalf("stats: %+v", st)
	}
	asked := map[string]int{}
	var sizes []int
	for _, q := range l.reqs {
		if q.Detail != nil {
			sizes = append(sizes, len(q.Detail))
			for k := range q.Detail {
				asked[k]++
			}
		}
	}

	for _, w := range ws {
		if asked[w] != 1 {
			t.Fatalf("author %.8s asked %d times; detail requests %v", w, asked[w], sizes)
		}
	}
	if !slices.Equal(sizes, []int{16, 4}) {
		t.Fatalf("detail requests %v", sizes)
	}
	if es := b.inbox(room, "bob"); len(es) != 20 {
		t.Fatalf("bob: %d entries", len(es))
	}
}

func TestPullRoundThatCannotMakeProgressEnds(t *testing.T) {
	t.Parallel()
	a, b, net, room := twoSynced(t)
	a.send(room, "alice", "again")
	net.tamper = func(_, _ string, resp *wire.PullResponse) {
		for i, w := range resp.Page {
			if r, err := core.ParseRecord(w); err == nil && len(r.Body()) > 0 {
				body := slices.Clone(r.Body())
				body[len(body)-3] ^= 1
				resp.Page[i] = wireOf(r.Header(), r.Sig(), body)
			}
		}
	}
	st, err := b.pullFrom(room, a, PullOpts{})
	if err != nil || st.Rounds != 1 || st.Stored != 0 || st.Same != 0 {
		t.Fatalf("stats: %+v %v", st, err)
	}
	st, err = b.pullFrom(room, a, PullOpts{})
	if err != nil || st.Rounds != 1 || st.SeenSame != 0 || st.Stored != 0 {
		t.Fatalf("again: %+v %v", st, err)
	}
}

func TestPullSizesInASixtyFourMachineRoomAfterThirtyDaysOfDailyRestarts(t *testing.T) {
	t.Parallel()
	if os.Getenv("A2P2_MODEL_DEEP") != "1" {
		t.Skip("measurement (26 s); run with A2P2_MODEL_DEEP=1")
	}
	clock := lclock()
	net := newMemNet()
	a := newPNode(t, net, "a", newLNode(t, "a", clock))
	b := newPNode(t, net, "b", newLNode(t, "b", clock))
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	b.pin(room, a.lnode)
	b.pull(room, a.lnode)
	var authors []*core.PrivateKey
	for i := 0; i < 62; i++ {
		seed := sha256.Sum256([]byte(fmt.Sprintf("sizes %d", i)))
		k := derive(seed[:])
		authors = append(authors, k)
		a.change(room, Change{Kind: core.EntryAdd, Target: k.NodeID(),
			Name: fmt.Sprintf("m%02d", i), History: true})
	}
	b.pull(room, a.lnode)
	start := *clock
	*clock = start.Add(30*24*time.Hour + time.Hour)
	write := func(k *core.PrivateKey, day int, prev *core.VerifiedRecord) *core.VerifiedRecord {
		f := core.RecordFields{Room: room, Epoch: fmt.Sprintf("%016x", 1+day*1000+int(k.NodeID()[0])), Seq: 1,
			Kind: core.KindMessage, Agent: "agent", Text: "a short message of about sixty bytes, as most are.",
			Created: start.Add(time.Duration(day) * 24 * time.Hour)}
		if prev != nil {
			p := prev.Fields()
			f.Links = []core.Link{{Epoch: p.Epoch, Seq: p.Seq, ID: prev.ID()}}
		}
		r, err := core.NewRecord(k, f)
		if err != nil {
			t.Fatal(err)
		}
		v, err := r.Verified(testKeys)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	last := map[int]*core.VerifiedRecord{}
	for day := 0; day < 30; day++ {
		for i, k := range authors {
			last[i] = write(k, day, last[i])
			for _, n := range []*pnode{a, b} {
				if out := n.take(last[i]); out != "stored" {
					t.Fatalf("day %d author %d: %s", day, i, out)
				}
			}
		}
	}
	b.mustPull(room, a, PullOpts{})
	report := func(what string, o PullOpts) {
		l := capture(net)
		n := len(net.reqBytes)
		st := b.mustPull(room, a, o)
		total := [2]int{}
		for i := n; i < len(net.reqBytes); i++ {
			total[0] += net.reqBytes[i]
			total[1] += net.respBytes[i]
			t.Logf("%s: request %d: %d bytes (detail for %d authors), response %d bytes (page %d)",
				what, i-n+1, net.reqBytes[i], len(l.reqs[i-n].Detail), net.respBytes[i], len(l.resps[i-n].Page))
		}
		t.Logf("%s: %d requests, %d bytes up, %d bytes down, stored %d", what, st.Requests, total[0], total[1], st.Stored)
	}
	report("64 machines, 1920 streams, idle", PullOpts{Offer: true})
	last[7] = write(authors[7], 30, last[7])
	a.take(last[7])
	report("64 machines, 1920 streams, one new message", PullOpts{Offer: true})

	*clock = clock.Add(15 * 24 * time.Hour)
	for _, n := range []*pnode{a, b} {
		if err := n.m.Prune(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	report("64 machines, 1920 streams, half fully expired, idle", PullOpts{Offer: true})
	last[7] = write(authors[7], 45, last[7])
	a.take(last[7])
	report("64 machines, 1920 streams, half fully expired, one new message", PullOpts{Offer: true})
}

func TestPullPageCarriesLinkedStreamsInOrder(t *testing.T) {
	t.Parallel()
	a, b, _, room := twoSynced(t)
	for i := 0; i < 4; i++ {
		a.restartP()
		a.send(room, "alice", fmt.Sprintf("after restart %d", i))
	}
	st := b.mustPull(room, a, PullOpts{})
	if st.Stored != 4 || st.Rounds != 2 {
		t.Fatalf("stats: %+v", st)
	}
	if es := b.inbox(room, "bob"); len(es) != 5 {
		t.Fatalf("bob: %d entries", len(es))
	}
}

func TestMatchingOfferClosesInOneRequest(t *testing.T) {
	t.Parallel()
	a, b, net, room := twoSynced(t)

	first := b.send(room, "bob", "starting")
	for _, r := range b.records(room) {
		if r.ID() == first {
			a.take(r)
		}
	}
	if _, ok := a.held(room, first); !ok {
		t.Fatal("missing first record before offer")
	}
	id := b.send(room, "bob", "ready")
	l := capture(net)
	st := b.mustPull(room, a, PullOpts{Offer: true})
	if st.Requests != 1 || st.Offered != 2 || !st.Closed || !l.resps[0].Same || len(l.resps[0].Authors) != 0 {
		t.Fatalf("expected one offer and a same answer: %+v", st)
	}
	if _, ok := a.held(room, id); !ok {
		t.Fatal("server did not keep the offer")
	}
	for _, side := range [][2]*pnode{{a, b}, {b, a}} {
		_, rows := observedOf(t, side[0], room, side[1].id)
		m, _ := observedMap(rows)
		if d := m[b.id].Detail; len(d) != 1 || d[0].C != 2 {
			t.Fatalf("%s did not observe both records: %+v", side[0].name, d)
		}
	}
}

func TestOfferWithConcurrentWriteNeedsDigests(t *testing.T) {
	t.Parallel()
	a, b, net, room := twoSynced(t)
	var left string

	a.x.atRelease = func(_, _ string, _ *wire.PullRequest) {
		a.x.atRelease = nil
		left = a.send(room, "alice", "left")
	}
	right := b.send(room, "bob", "right")
	l := capture(net)
	b.mustPull(room, a, PullOpts{Offer: true})
	if len(l.reqs[0].Offer) != 1 || l.resps[0].Same || len(l.resps[0].Digests) == 0 {
		t.Fatal("an offer alone cannot close a differing round")
	}
	if _, ok := a.held(room, right); !ok {
		t.Fatal("missing offer")
	}
	if _, ok := b.held(room, left); !ok {
		t.Fatal("missing concurrent write")
	}
}

func TestStoredOfferKeepsDigestsUnlessComplete(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"wait", "seen", "cut", "log", "missing-log", "refused"} {
		t.Run(kind, func(t *testing.T) {
			a, b, net, room := twoSynced(t)
			entries, err := b.r.Offer(room)
			if err != nil {
				t.Fatal(err)
			}
			b.send(room, "bob", "ready")
			l := capture(net)
			net.tamperReq = func(_, _ string, q *wire.PullRequest) {
				if len(q.Offer) == 0 {
					return
				}
				switch kind {
				case "wait":
					q.WaitMS = 1
				case "seen":
					q.Seen = q.Sum
				case "cut":
					q.OfferMore = true
				case "missing-log":
					q.Log.Heads = []string{a.r.rooms[room].createID}
				case "refused":
					q.Offer = append(q.Offer, []byte("{}"))
				case "log":
					q.Log.Entries = append(q.Log.Entries, entries[0])
				}
			}
			b.mustPull(room, a, PullOpts{Offer: true})
			if len(l.reqs[0].Offer) == 0 || l.resps[0].Same || l.resps[0].Sum != l.reqs[0].Sum {
				t.Fatalf("expected matching digests after %d offered records, same=%v", len(l.reqs[0].Offer), l.resps[0].Same)
			}
			if kind == "missing-log" && len(l.resps[0].Log.Entries) == 0 {
				t.Fatal("missing log entry was not sent")
			}
		})
	}
}

func BenchmarkPullOpening(b *testing.B) {
	for _, size := range []int{4, 64, wire.MaxPullAuthors} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			q := &wire.PullRequest{Sum: wire.Sum(nil)}
			resp := &wire.PullResponse{V: wire.PullVersion, Log: wire.PullLog{Heads: []string{fmt.Sprintf("%064x", 1)}}, Digests: map[string]string{}}
			for i := range size {
				id := fmt.Sprintf("%064x", i)
				resp.Authors = append(resp.Authors, id)
				if i%2 == 0 {
					resp.Digests[id] = fmt.Sprintf("%096x", i)
				}
			}
			resp.Sum = wire.Sum(resp.Digests)
			own := summary{authors: slices.Clone(resp.Authors)}
			slices.Reverse(resp.Authors)
			b.ReportAllocs()
			for b.Loop() {
				if err := checkResponse(resp, q, wire.MaxResponseBytes); err != nil {
					b.Fatal(err)
				}
				rows := openingRows(resp, own, nil)
				if len(rows) != size || len(differingAuthors(own, resp)) != size/2 {
					b.Fatal("unexpected author count")
				}
			}
		})
	}
}

func TestPullOpeningUsesOnlySharedAuthorsWithDifferentDigests(t *testing.T) {
	t.Parallel()
	id := func(i int) string { return fmt.Sprintf("%064x", i) }
	local := []wire.StreamDetail{{E: "local", C: 1}}
	prior := []wire.StreamDetail{{E: "prior", C: 2}}
	d := wire.Digest(local)
	own := summary{
		authors: []string{id(1), id(2), id(3), id(4)},
		digests: map[string]string{id(1): d, id(2): d, id(3): d},
		detail:  map[string][]wire.StreamDetail{id(1): local, id(2): local, id(3): local},
	}
	q := &wire.PullRequest{Sum: own.sum()}
	resp := &wire.PullResponse{
		V: wire.PullVersion, Log: wire.PullLog{Heads: []string{id(1)}},
		Authors: []string{id(5), id(4), id(3), id(2)},
		Digests: map[string]string{id(5): wire.Digest(prior), id(4): d, id(3): d},
	}
	resp.Sum = wire.Sum(resp.Digests)
	if err := checkResponse(resp, q, wire.MaxResponseBytes); err != nil {
		t.Fatal(err)
	}
	if got := differingAuthors(own, resp); !slices.Equal(got, []string{id(2), id(4)}) {
		t.Fatalf("differing authors: %v", got)
	}
	old := map[string]store.Observation{
		id(5): {Digest: wire.Digest(prior), Detail: prior},
		id(4): {Digest: wire.Digest(prior), Detail: prior},
	}
	rows := openingRows(resp, own, old)
	if len(rows) != 4 || wire.Digest(rows[0].Detail) != wire.Digest(prior) || wire.Digest(rows[2].Detail) != d {
		t.Fatalf("expected prior detail for 5 and local detail for 3: %+v", rows)
	}
	if rows[3].Author != id(2) || rows[3].Detail == nil || len(rows[3].Detail) != 0 || rows[1].Detail != nil {
		t.Fatalf("expected known empty detail for 2 and unknown detail for 4: %+v", rows)
	}
	resp.Authors[3] = id(3)
	if checkResponse(resp, q, wire.MaxResponseBytes) == nil {
		t.Fatal("accepted a duplicate author")
	}
	resp.Authors[3] = id(2)
	resp.Digests[id(1)] = d
	resp.Sum = wire.Sum(resp.Digests)
	if checkResponse(resp, q, wire.MaxResponseBytes) == nil {
		t.Fatal("accepted a digest for an unlisted author")
	}
}

func TestRestoredPeerGetsTheWholeOfferedSuffixOnceInOrder(t *testing.T) {
	t.Parallel()
	for _, capAt := range []int{0, 1, 2, 3} {
		t.Run(fmt.Sprintf("cut_after_%d", capAt), func(t *testing.T) {
			checkRestoredSuffix(t, capAt)
		})
	}
}

func checkRestoredSuffix(t *testing.T, capAt int) {
	a, b, net, room := pairWithHistory(t)
	a.send(room, "alice", "one")
	b.mustPull(room, a, PullOpts{})
	old := snapshot(t, b)
	second := a.send(room, "alice", "two")
	b.mustPull(room, a, PullOpts{})
	a.mustPull(room, b, PullOpts{})
	third := a.send(room, "alice", "three")
	fourth := a.send(room, "alice", "four")
	restoreFrom(t, b, old)
	log := capture(net)
	opts := PullOpts{Offer: true, OfferLimit: 1}
	first := 0
	if capAt != 0 {
		limit := pullMaxRequests
		a.x.maxRequests = capAt
		cut := a.mustPull(room, b, opts)
		if !cut.Capped {
			t.Fatalf("expected a cut after %d requests: %+v", capAt, cut)
		}
		first = cut.Offered
		a.x.maxRequests = limit
	}
	stats := a.mustPull(room, b, opts)
	var offered []string
	for _, req := range log.reqs {
		for _, wire := range req.Offer {
			r, err := core.ParseRecord(wire)
			if err != nil {
				t.Fatal(err)
			}
			offered = append(offered, r.ID())
		}
	}
	want := []string{third, fourth, second, third, fourth}
	if capAt == 1 {
		want = []string{third, second, third, fourth}
	}
	if stats.Capped || stats.Offered+first != 3 || !slices.Equal(offered, want) {
		t.Fatalf("offers %v, stats %+v", offered, stats)
	}
	wantKinds(t, b.inbox(room, "bob"), "message:one", "message:two", "message:three", "message:four")
}
