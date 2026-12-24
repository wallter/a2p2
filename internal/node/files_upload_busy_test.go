package node

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

type putGate struct {
	wire.FileTransport
	mu    sync.Mutex
	puts  map[string]int
	enter chan struct{}
	open  chan struct{}
	once  sync.Once
}

func (g *putGate) PutFile(ctx context.Context, peer string, q wire.FilePut, body io.Reader) (int, int64, error) {
	g.mu.Lock()
	g.puts[q.SHA384]++
	g.mu.Unlock()
	g.once.Do(func() { close(g.enter) })
	select {
	case <-g.open:
	case <-ctx.Done():
		return 0, 0, ctx.Err()
	}
	return g.FileTransport.PutFile(ctx, peer, q, body)
}

func uploadBusyScene(t *testing.T) (a, b *fnode, room string, ws []wire.PullWant, g *putGate) {
	t.Helper()
	a, b, _, room, ws, g = uploadBusySceneWith(t, 0)
	return
}

func uploadBusySceneWith(t *testing.T, extra int) (a, b *fnode, more []*fnode, room string, ws []wire.PullWant, g *putGate) {
	t.Helper()
	a, b, more, room, ws, g, _ = uploadBusySceneOf(t, extra, 3)
	return
}

func uploadBusySceneOf(t *testing.T, extra, fetch int) (a, b *fnode, more []*fnode, room string, ws []wire.PullWant, g *putGate, shas []string) {
	t.Helper()
	names := []string{"a", "b"}
	for i := range extra {
		names = append(names, fmt.Sprintf("m%d", i))
	}
	ns := filesNet(t, names...)
	a, b, more = ns[0], ns[1], ns[2:]
	room = carryRoom(t, a, b, more...)
	_, res := a.sendFiles(room, "alice", "three", writeSource(t, "x.bin", "one!"), writeSource(t, "y.bin", "two!"), writeSource(t, "z.bin", "tri!"))
	a.pullAll(room, b)
	b.tickFiles()
	a.pullAll(room, b)
	b.inbox(room, "agent-b")
	for _, f := range res.Files {
		shas = append(shas, f.SHA384)
	}
	for _, sha := range shas[:fetch] {
		if _, err := b.f.Fetch(context.Background(), FetchOpts{Agent: "agent-b", Room: room, SHA384: sha}); err != nil {
			t.Fatal(err)
		}
	}
	b.f.Wait()
	ws = b.fileWants(t, room)
	g = &putGate{FileTransport: a.f.t, puts: map[string]int{}, enter: make(chan struct{}), open: make(chan struct{})}
	a.f.t = g
	a.f.busyRetry = time.Millisecond
	return
}

func (n *fnode) fileWants(t *testing.T, room string) (ws []wire.PullWant) {
	t.Helper()
	for _, w := range n.wants(t, room) {
		if !w.List {
			ws = append(ws, wire.PullWant{M: w.Msg, V: w.Version, H: w.SHA384})
		}
	}
	return ws
}

func (f *Files) upState() (pending, known, queues int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.upPending, len(f.upKnown), len(f.upq)
}

func (f *Files) waitIdle(t *testing.T) {
	t.Helper()
	f.Wait()
	if p, k, q := f.upState(); p != 0 || k != 0 || q != 0 {
		t.Fatalf("after the work: %d pending, %d known, %d queues", p, k, q)
	}
}

func allHere(t *testing.T, b *fnode, room string, ws []wire.PullWant) {
	t.Helper()
	for _, w := range ws {
		if r := b.fileStateOf(t, room, w.H); r != "here" {
			t.Errorf("file %s is %q", w.H[:8], r)
		}
	}
}

func TestAConnectInOnlyPeerAnswersWantsOfOverlappingPullRoundsWithoutWaitingForTheWantToRepeat(t *testing.T) {
	t.Parallel()
	a, b, room, ws, g := uploadBusyScene(t)
	a.f.answerWants(room, b.id, ws[:1])
	<-g.enter
	a.f.answerWants(room, b.id, ws[1:2])
	a.f.answerWants(room, b.id, ws[2:])
	if p, _, _ := a.f.upState(); p != 2 {
		t.Fatalf("%d wants waiting behind the first upload", p)
	}
	close(g.open)
	a.f.waitIdle(t)
	allHere(t, b, room, ws)
}

func TestADuplicateWantInOverlappingPullRoundsIsUploadedOnce(t *testing.T) {
	t.Parallel()
	a, b, room, ws, g := uploadBusyScene(t)
	a.f.answerWants(room, b.id, ws[:2])
	<-g.enter
	a.f.answerWants(room, b.id, ws[:1])
	a.f.answerWants(room, b.id, ws[1:2])
	a.f.answerWants(room, b.id, ws[1:2])
	if p, k, _ := a.f.upState(); p != 1 || k != 2 {
		t.Fatalf("%d pending, %d known", p, k)
	}
	close(g.open)
	a.f.waitIdle(t)
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, w := range ws[:2] {
		if n := g.puts[w.H]; n != 1 {
			t.Fatalf("%d uploads of one file for one want", n)
		}
	}
}

func TestAWantForANewerVersionIsNotHiddenByAnOlderOneOfTheSameFile(t *testing.T) {
	t.Parallel()
	a, b, room, ws, g := uploadBusyScene(t)
	a.f.answerWants(room, b.id, ws[:1])
	<-g.enter
	old := ws[1]
	old.V = strings.Repeat("e", 64)
	a.f.answerWants(room, b.id, []wire.PullWant{old})
	a.f.answerWants(room, b.id, ws[1:2])
	if p, _, _ := a.f.upState(); p != 2 {
		t.Fatalf("%d pending: the older version hid the newer", p)
	}
	close(g.open)
	a.f.waitIdle(t)
	if r := b.fileStateOf(t, room, ws[1].H); r != "here" {
		t.Fatalf("the file is %q", r)
	}
}

func TestWantsBeyondTheUploadQueueCapsAreDroppedWhileAllSlotsAreBusy(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		a, b, more, room, ws, g := uploadBusySceneWith(t, 2)
		c, d := more[0], more[1]
		close(g.open)
		a.f.busyRetry = time.Hour
		for i := range core.FileTransfers {
			release, err := a.f.tr.take(fmt.Sprintf("slot-%d", i), dirOut)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
		}
		fake := func(i int) wire.PullWant {
			return wire.PullWant{M: strings.Repeat("1", 64), V: strings.Repeat("2", 64), H: fmt.Sprintf("%096d", i)}
		}
		for _, peer := range []*fnode{b, c} {
			a.f.answerWants(room, peer.id, ws[:1])
			for r := range 3 {
				var batch []wire.PullWant
				for i := range core.MaxWants {
					batch = append(batch, fake(r*core.MaxWants+i))
				}
				a.f.answerWants(room, peer.id, batch)
			}
		}
		synctest.Wait()
		if p, k, q := a.f.upState(); p != core.UploadQueueAll || k != core.UploadQueueAll || q != 2 {
			t.Fatalf("%d pending, %d known, %d queues against a global cap of %d with both workers waiting for a slot", p, k, q, core.UploadQueueAll)
		}
		a.f.mu.Lock()
		n := len(a.f.upq[b.id].items)
		a.f.mu.Unlock()
		if n != core.UploadQueuePeer {
			t.Fatalf("%d wants queued for one peer", n)
		}
		a.f.answerWants(room, d.id, ws[2:3])
		a.f.mu.Lock()
		_, held := a.f.upKnown[upKey(d.id, room, ws[2])]
		_, queue := a.f.upq[d.id]
		a.f.mu.Unlock()
		if held || queue {
			t.Fatal("a fresh want of a third peer was taken beyond the global cap")
		}
		p0, k0, q0 := a.f.upState()
		a.f.answerWants(room, b.id, []wire.PullWant{fake(9999)})
		if p, k, q := a.f.upState(); p != p0 || k != k0 || q != q0 {
			t.Fatalf("a want at the caps changed the queues: %d,%d,%d to %d,%d,%d", p0, k0, q0, p, k, q)
		}
		a.f.Close()
	})
}

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func TestAStaleWantNeverReachesTheUploadWhileARepeatOfItDoes(t *testing.T) {
	t.Parallel()
	a, b, room, ws, g := uploadBusyScene(t)
	close(g.open)
	clock := &testClock{t: time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)}
	a.f.upNow = clock.now
	release, err := a.f.tr.take(b.id, dirOut)
	if err != nil {
		t.Fatal(err)
	}
	a.f.answerWants(room, b.id, ws[:2])
	clock.add(core.WantRepeat - time.Second)
	a.f.answerWants(room, b.id, ws[1:2])
	clock.add(2 * time.Second)
	release()
	a.f.waitIdle(t)
	g.mu.Lock()
	defer g.mu.Unlock()
	if n := g.puts[ws[0].H]; n != 0 {
		t.Fatalf("a want past the repeat time was uploaded %d times", n)
	}
	if n := g.puts[ws[1].H]; n != 1 {
		t.Fatalf("a want repeated while it waited was uploaded %d times", n)
	}
}

func TestWantsOfRealPullRoundsThatOverlapAnUploadAllArriveBeforeTheyAreAdvertisedAgain(t *testing.T) {
	t.Parallel()
	a, b, room, ws, g := uploadBusyScene(t)
	a.mustPull(room, b.pnode, PullOpts{Offer: true})
	<-g.enter
	if p, _, _ := a.f.upState(); p != 2 {
		t.Fatalf("%d wants queued behind the first upload by a real pull round", p)
	}
	*a.clock = a.clock.Add(core.WantRepeat + time.Second)
	a.mustPull(room, b.pnode, PullOpts{Offer: true})
	if p, k, _ := a.f.upState(); p != 2 || k != 3 {
		t.Fatalf("%d pending, %d known after the same wants came again", p, k)
	}
	close(g.open)
	a.f.waitIdle(t)
	allHere(t, b, room, ws)
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, w := range ws {
		if n := g.puts[w.H]; n != 1 {
			t.Fatalf("%d uploads of one file", n)
		}
	}
}

func TestTheUploadDeadlineStartsWhenTheSlotIsTakenNotWhenTheWantWasQueued(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		a, b, room, ws, g := uploadBusyScene(t)
		close(g.open)
		a.f.uploadLife = 2 * time.Second
		a.f.busyRetry = time.Second
		release, err := a.f.tr.take(b.id, dirOut)
		if err != nil {
			t.Fatal(err)
		}
		a.f.answerWants(room, b.id, ws[:1])
		synctest.Wait()
		time.Sleep(a.f.uploadLife + 250*time.Millisecond)
		release()
		a.f.waitIdle(t)
		if r := b.fileStateOf(t, room, ws[0].H); r != "here" {
			t.Fatalf("the file is %q after waiting longer than the deadline for the slot", r)
		}
	})
}

func waitPuts(t *testing.T, g *putGate, n int) {
	t.Helper()
	for range 500 {
		g.mu.Lock()
		total := 0
		for _, c := range g.puts {
			total += c
		}
		g.mu.Unlock()
		if total >= n {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("fewer than %d uploads began", n)
}

func fakeWant(i int) wire.PullWant {
	return wire.PullWant{M: strings.Repeat("1", 64), V: strings.Repeat("2", 64), H: fmt.Sprintf("%096d", i)}
}

func TestAWantThatExpiresBetweenItsCheckAndTheSlotIsNotUploaded(t *testing.T) {
	t.Parallel()
	a, b, room, ws, g := uploadBusyScene(t)
	close(g.open)
	clock := &testClock{t: time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)}
	a.f.upNow = clock.now
	reached, proceed := make(chan struct{}), make(chan struct{})
	var once sync.Once
	a.m.testHook = func(p string) error {
		if p == "upload:take" {
			once.Do(func() {
				close(reached)
				<-proceed
			})
		}
		return nil
	}
	a.f.answerWants(room, b.id, ws[:1])
	<-reached
	clock.add(core.WantRepeat + time.Second)
	close(proceed)
	a.f.waitIdle(t)
	g.mu.Lock()
	defer g.mu.Unlock()
	if n := g.puts[ws[0].H]; n != 0 {
		t.Fatalf("a want that expired before it took the slot was uploaded %d times", n)
	}
}

func TestAnExpiredBacklogOfOtherPeersDoesNotFillTheGlobalCap(t *testing.T) {
	t.Parallel()
	a, b, more, room, ws, g := uploadBusySceneWith(t, 2)
	clock := &testClock{t: time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)}
	a.f.upNow = clock.now
	peers := []*fnode{b, more[0]}
	for i, peer := range peers {
		a.f.answerWants(room, peer.id, ws[i:i+1])
	}
	waitPuts(t, g, 2)
	for _, peer := range peers {
		var batch []wire.PullWant
		for i := range core.MaxWants {
			batch = append(batch, fakeWant(i))
		}
		a.f.answerWants(room, peer.id, batch)
	}
	if p, _, _ := a.f.upState(); p != core.UploadQueueAll {
		t.Fatalf("%d pending, want the global cap", p)
	}
	clock.add(core.WantRepeat + time.Second)
	hold, err := a.f.tr.take(more[1].id, dirOut)
	if err != nil {
		t.Fatal(err)
	}
	defer hold()
	a.f.answerWants(room, more[1].id, ws[2:3])
	a.f.mu.Lock()
	fresh := a.f.upKnown[upKey(more[1].id, room, ws[2])] != nil
	left := len(a.f.upq[b.id].items) + len(a.f.upq[more[0].id].items)
	a.f.mu.Unlock()
	if !fresh || left != 0 {
		t.Fatalf("fresh want present %v, %d backlog entries left", fresh, left)
	}
	close(g.open)
	a.f.Close()
}

func TestARepeatAfterAFreshWantAtAFullQueueStillRenewsTheWaitingOne(t *testing.T) {
	t.Parallel()
	a, b, room, ws, g := uploadBusyScene(t)
	clock := &testClock{t: time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)}
	a.f.upNow = clock.now
	a.f.answerWants(room, b.id, ws[:1])
	waitPuts(t, g, 1)
	batch := []wire.PullWant{ws[1]}
	for i := 1; i < core.UploadQueuePeer; i++ {
		batch = append(batch, fakeWant(i))
	}
	a.f.answerWants(room, b.id, batch)
	clock.add(core.WantRepeat - time.Second)
	a.f.answerWants(room, b.id, []wire.PullWant{fakeWant(9999), ws[1]})
	a.f.mu.Lock()
	it := a.f.upKnown[upKey(b.id, room, ws[1])]
	renewed := it != nil && it.at.Equal(clock.now())
	a.f.mu.Unlock()
	if !renewed {
		t.Fatal("the repeat behind a refused want did not renew the waiting one")
	}
	close(g.open)
	a.f.Close()
}

func TestARepeatThatArrivesAfterAWantExpiredStillGetsOneUpload(t *testing.T) {
	t.Parallel()
	a, b, room, ws, g := uploadBusyScene(t)
	close(g.open)
	clock := &testClock{t: time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)}
	a.f.upNow = clock.now
	release, err := a.f.tr.take(b.id, dirOut)
	if err != nil {
		t.Fatal(err)
	}
	a.f.answerWants(room, b.id, ws[:1])
	clock.add(core.WantRepeat + time.Second)
	a.f.answerWants(room, b.id, ws[:1])
	release()
	a.f.waitIdle(t)
	g.mu.Lock()
	defer g.mu.Unlock()
	if n := g.puts[ws[0].H]; n != 1 {
		t.Fatalf("a want repeated at its expiry was uploaded %d times", n)
	}
	allHere(t, b, room, ws[:1])
}

func TestExpiredWantsThatWorkersAreWaitingWithDoNotFillTheGlobalCap(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		a, b, more, room, ws, g := uploadBusySceneWith(t, 2)
		close(g.open)
		a.f.busyRetry = time.Hour
		clock := &testClock{t: time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)}
		a.f.upNow = clock.now
		for i := range core.FileTransfers {
			release, err := a.f.tr.take(fmt.Sprintf("slot-%d", i), dirOut)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
		}
		for _, peer := range []*fnode{b, more[0]} {
			a.f.answerWants(room, peer.id, ws[:1])
			var batch []wire.PullWant
			for i := range core.MaxWants - 1 {
				batch = append(batch, fakeWant(i))
			}
			a.f.answerWants(room, peer.id, batch)
		}
		synctest.Wait()
		if p, _, _ := a.f.upState(); p != core.UploadQueueAll {
			t.Fatalf("%d pending, want the global cap", p)
		}
		clock.add(core.WantRepeat + time.Second)
		a.f.answerWants(room, more[1].id, ws[2:3])
		a.f.mu.Lock()
		_, fresh := a.f.upKnown[upKey(more[1].id, room, ws[2])]
		known := len(a.f.upKnown)
		a.f.mu.Unlock()
		if !fresh || known != 1 {
			t.Fatalf("fresh want present %v, %d keys held", fresh, known)
		}
		a.f.Close()
	})
}

func TestWantsForFilesWeCannotServeExpireAndFreeTheirPlaces(t *testing.T) {
	t.Parallel()
	a, b, room, ws, g := uploadBusyScene(t)
	close(g.open)
	clock := &testClock{t: time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)}
	a.f.upNow = clock.now
	release, err := a.f.tr.take(b.id, dirOut)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	a.f.busyRetry = time.Hour
	a.f.answerWants(room, b.id, ws[:1])
	var batch []wire.PullWant
	for i := range core.MaxWants - 1 {
		batch = append(batch, fakeWant(i))
	}
	a.f.answerWants(room, b.id, batch)
	if p, _, _ := a.f.upState(); p != core.UploadQueuePeer {
		t.Fatalf("%d places held", p)
	}
	clock.add(core.WantRepeat + time.Second)
	a.f.answerWants(room, b.id, []wire.PullWant{fakeWant(500)})
	a.f.mu.Lock()
	n := len(a.f.upq[b.id].items)
	a.f.mu.Unlock()
	if n != 1 {
		t.Fatalf("%d entries after the expiry of the rest", n)
	}
}

func TestAWantQueuedBehindAnUploadIsNotSentOnceItsRecipientIsRemoved(t *testing.T) {
	t.Parallel()
	a, b, room, ws, g := uploadBusyScene(t)
	a.f.answerWants(room, b.id, ws[:1])
	<-g.enter
	a.f.answerWants(room, b.id, ws[1:2])
	if p, _, _ := a.f.upState(); p != 1 {
		t.Fatalf("%d queued", p)
	}
	a.change(room, Change{Kind: core.EntryRemove, Target: b.id})
	close(g.open)
	a.f.waitIdle(t)
	g.mu.Lock()
	defer g.mu.Unlock()
	if n := g.puts[ws[1].H]; n != 0 {
		t.Fatalf("a want queued before its recipient was removed was uploaded %d times", n)
	}
}

func TestAWantFirstAdvertisedByASecondPullWhileAnUploadIsBlockedArrivesBeforeAThirdPull(t *testing.T) {
	t.Parallel()
	a, b, _, room, ws, g, shas := uploadBusySceneOf(t, 0, 1)
	if len(ws) != 1 {
		t.Fatalf("%d wants before the second file is asked for", len(ws))
	}
	a.mustPull(room, b.pnode, PullOpts{Offer: true})
	<-g.enter
	if _, err := b.f.Fetch(context.Background(), FetchOpts{Agent: "agent-b", Room: room, SHA384: shas[1]}); err != nil {
		t.Fatal(err)
	}
	b.f.Wait()
	a.mustPull(room, b.pnode, PullOpts{Offer: true})
	if p, _, _ := a.f.upState(); p != 1 {
		t.Fatalf("%d wants queued by the second pull", p)
	}
	close(g.open)
	a.f.waitIdle(t)
	for _, sha := range shas[:2] {
		if r := b.fileStateOf(t, room, sha); r != "here" {
			t.Fatalf("file %s is %q before any third pull", sha[:8], r)
		}
	}
}

func TestAnUploadBlockedAfterTakingItsSlotIsCutByTheUploadLifeAndFreesTheSlot(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		a, b, room, ws, g := uploadBusyScene(t)
		a.f.uploadLife = 300 * time.Millisecond
		a.f.answerWants(room, b.id, ws[:1])
		<-g.enter
		a.f.waitIdle(t)
		release, err := a.f.tr.take(b.id, dirOut)
		if err != nil {
			t.Fatalf("the slot of a blocked upload was not released: %v", err)
		}
		release()
		if r := b.fileStateOf(t, room, ws[0].H); r == "here" {
			t.Fatal("a blocked upload delivered the file")
		}
	})
}
