package node

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

type memSecrets struct {
	net     *memNet
	mu      sync.Mutex
	servers map[string]*SecretServer
	puts    map[string]int
	gets    map[string]int
	gate    chan struct{}
	started chan struct{}

	failGet       int
	retryAfter    time.Duration
	getRetryAfter time.Duration
}

func newMemSecrets(net *memNet) *memSecrets {
	return &memSecrets{net: net, servers: map[string]*SecretServer{}, puts: map[string]int{}, gets: map[string]int{}}
}

type memSecretLink struct {
	n    *memSecrets
	from string
}

func (l memSecretLink) reach(peer string) (*SecretServer, error) {
	l.n.net.mu.Lock()
	down := l.n.net.down[peer] || l.n.net.down[l.from] || l.n.net.noInbound[peer]
	l.n.net.mu.Unlock()
	l.n.mu.Lock()
	defer l.n.mu.Unlock()
	if down || l.n.servers[peer] == nil {
		return nil, errUnreachable
	}
	return l.n.servers[peer], nil
}

func secretErr(err error) error {
	var pe *wire.PullError
	if !errors.As(err, &pe) {
		return err
	}
	switch pe.Status {
	case 404:
		return wire.ErrSecretNotHeld
	case 403:
		return wire.ErrSecretNotMember
	}
	return &wire.SecretRetryError{After: pe.RetryAfter}
}

func (l memSecretLink) GetSecret(ctx context.Context, peer, room, msg, id string) ([]byte, time.Duration, error) {
	l.n.mu.Lock()
	l.n.gets[l.from]++
	fail := l.n.failGet == l.n.gets[l.from]
	after := l.n.getRetryAfter
	l.n.mu.Unlock()
	if after > 0 {
		return nil, 0, &wire.SecretRetryError{After: after}
	}
	if fail {
		return nil, 0, errUnreachable
	}
	s, err := l.reach(peer)
	if err != nil {
		return nil, 0, err
	}
	data, rem, err := s.ServeSecretGet(ctx, l.from, room, msg, id)
	return data, rem, secretErr(err)
}

func (l memSecretLink) PutSecret(ctx context.Context, peer, room, msg, id string, data []byte, remaining time.Duration) error {
	l.n.mu.Lock()
	l.n.puts[l.from+">"+peer]++
	gate, started, after := l.n.gate, l.n.started, l.n.retryAfter
	l.n.mu.Unlock()
	if after > 0 {
		return &wire.SecretRetryError{After: after}
	}
	if gate != nil {
		started <- struct{}{}
		<-gate
	}
	s, err := l.reach(peer)
	if err != nil {
		return err
	}
	return secretErr(s.ServeSecretPut(ctx, l.from, room, msg, id, data, remaining))
}

func (ms *memSecrets) putsOf(from, to string) int {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	return ms.puts[from+">"+to]
}

type xnode struct {
	*fnode
	s *Secrets
}

func secretsNet(t *testing.T, on map[string]bool, names ...string) ([]*xnode, *memSecrets) {
	t.Helper()
	ns := filesNet(t, names...)
	ms := newMemSecrets(ns[0].net)
	var out []*xnode
	for _, n := range ns {
		sn := &xnode{fnode: n}
		if on[n.name] {
			n.m.secretsOn, n.m.secrets = true, newSecretRAM()
		}
		sn.s = NewSecrets(n.r, memSecretLink{ms, n.id})
		t.Cleanup(sn.s.Close)
		ms.servers[n.id] = NewSecretServer(n.r)
		out = append(out, sn)
	}
	return out, ms
}

func (n *xnode) tickSecrets() {
	n.s.Pump(context.Background())
	n.s.Tick(context.Background())
	n.s.Wait()
}

func (n *xnode) advance(d time.Duration) { *n.clock = n.clock.Add(d) }

func sendCarrier(t *testing.T, a *xnode, room string, to []*xnode, pw string, ttl time.Duration) (msg, id string) {
	t.Helper()
	id = strings.Repeat("cd", core.SecretIDHexLen/2)
	a.tick()
	s, err := a.m.Send(context.Background(), Draft{Room: room, Agent: "alice", Text: "a secret is on its way", Secret: id})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, n := range to {
		ids = append(ids, n.id)
	}
	if err := a.m.HoldSecret(room, s.ID, id, ids, []byte(pw), ttl); err != nil {
		t.Fatal(err)
	}
	return s.ID, id
}

func heldBy(n *xnode, room, msg, id string) bool {
	_, ok := n.m.secrets.Take(secretKey{Room: room, Msg: msg, ID: id}, n.m.now())
	return ok
}

func TestTheAuthorPushesASecretOnceTheRecipientHasTheCarryingMessageAndBacksOffBefore(t *testing.T) {
	t.Parallel()
	ns, ms := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	msg, id := sendCarrier(t, a, room, []*xnode{b}, "pw", time.Hour)
	a.tickSecrets()
	if ms.putsOf(a.id, b.id) != 1 || heldBy(b, room, msg, id) {
		t.Fatalf("before the carrier arrived: puts %d, held %v", ms.putsOf(a.id, b.id), heldBy(b, room, msg, id))
	}
	a.advance(time.Second)
	a.tickSecrets()
	if ms.putsOf(a.id, b.id) != 1 {
		t.Fatalf("retried inside the backoff: %d puts", ms.putsOf(a.id, b.id))
	}
	b.pullAll(room, a.fnode)
	a.advance(secretPutBackoffMin + time.Second)
	a.tickSecrets()
	if !heldBy(b, room, msg, id) || ms.putsOf(a.id, b.id) != 2 {
		t.Fatalf("after the carrier arrived: puts %d, held %v", ms.putsOf(a.id, b.id), heldBy(b, room, msg, id))
	}
	a.advance(secretRepushEvery / 2)
	a.tickSecrets()
	if ms.putsOf(a.id, b.id) != 2 {
		t.Fatalf("pushed again inside the repush interval: %d", ms.putsOf(a.id, b.id))
	}
}

func TestARecipientThatLostItsCopyIsPushedAgainAfterTheRepushInterval(t *testing.T) {
	t.Parallel()
	ns, ms := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	msg, id := sendCarrier(t, a, room, []*xnode{b}, "pw", time.Hour)
	b.pullAll(room, a.fnode)
	a.tickSecrets()
	if !heldBy(b, room, msg, id) || ms.putsOf(a.id, b.id) != 1 {
		t.Fatalf("first push: held %v, puts %d", heldBy(b, room, msg, id), ms.putsOf(a.id, b.id))
	}
	b.m.secrets = newSecretRAM()
	a.advance(secretRepushEvery + time.Second)
	a.tickSecrets()
	if !heldBy(b, room, msg, id) || ms.putsOf(a.id, b.id) != 2 {
		t.Fatalf("after the interval: held %v, puts %d", heldBy(b, room, msg, id), ms.putsOf(a.id, b.id))
	}
	ms.mu.Lock()
	gets := ms.gets[b.id]
	ms.mu.Unlock()
	if gets != 0 {
		t.Fatalf("the recipient asked %d times; the author should have pushed", gets)
	}
	a.advance(time.Hour)
	a.tickSecrets()
	if ms.putsOf(a.id, b.id) != 2 {
		t.Fatalf("pushed after the secret expired: %d", ms.putsOf(a.id, b.id))
	}
}

func TestADialOutOnlyRecipientFetchesASecretTheAuthorCannotPush(t *testing.T) {
	t.Parallel()
	ns, ms := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	msg, id := sendCarrier(t, a, room, []*xnode{b}, "pw", time.Hour)
	b.pullAll(room, a.fnode)
	b.net.noInbound[b.id] = true
	a.tickSecrets()
	if ms.putsOf(a.id, b.id) != 1 || heldBy(b, room, msg, id) {
		t.Fatal("the push should have failed to dial")
	}
	b.tickSecrets()
	data, ok := b.m.secrets.Take(secretKey{Room: room, Msg: msg, ID: id}, b.m.now())
	if !ok || string(data) != "pw" {
		t.Fatalf("the recipient did not fetch: %q %v", data, ok)
	}
	if got, _ := b.m.TakeSecret(context.Background(), room, msg, id); string(got) != "pw" {
		t.Fatalf("TakeSecret: %q", got)
	}
}

func TestAMemberTheAuthorDidNotListNeverGetsTheSecret(t *testing.T) {
	t.Parallel()
	ns, ms := secretsNet(t, map[string]bool{"a": true, "b": true, "c": true}, "a", "b", "c")
	a, b, c := ns[0], ns[1], ns[2]
	room := fileRoom(t, a.fnode, b.fnode, c.fnode)
	msg, id := sendCarrier(t, a, room, []*xnode{b}, "pw", time.Hour)
	b.pullAll(room, a.fnode)
	c.pullAll(room, a.fnode)
	a.tickSecrets()
	c.tickSecrets()
	c.advance(time.Minute)
	c.tickSecrets()
	if heldBy(c, room, msg, id) || c.m.secrets.Holds(room, msg) || ms.putsOf(a.id, c.id) != 0 {
		t.Fatal("an unlisted member got the secret")
	}
	if !heldBy(b, room, msg, id) {
		t.Fatal("the listed member did not")
	}
}

func TestAWithdrawalAppliedOnTheRecipientZeroesItsCopyOnTheNextTick(t *testing.T) {
	t.Parallel()
	ns, _ := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	msg, id := sendCarrier(t, a, room, []*xnode{b}, "pw", time.Hour)
	b.pullAll(room, a.fnode)
	a.tickSecrets()
	if !heldBy(b, room, msg, id) {
		t.Fatal("not delivered")
	}
	a.tick()
	if _, err := a.m.Withdraw(context.Background(), room, "alice", msg); err != nil {
		t.Fatal(err)
	}
	b.pullAll(room, a.fnode)
	if !b.m.secrets.Holds(room, msg) {
		t.Fatal("zeroed before the tick, so the tick proves nothing")
	}
	b.tickSecrets()
	if b.m.secrets.Holds(room, msg) {
		t.Fatal("the copy survived the tick")
	}
	a.tickSecrets()
	if a.m.secrets.Holds(room, msg) {
		t.Fatal("the author kept a withdrawn secret")
	}
	b.advance(time.Minute)
	b.tickSecrets()
	if b.m.secrets.Holds(room, msg) {
		t.Fatal("fetched a withdrawn secret again")
	}
}

func TestACarrierMissingFromTheStoreZeroesTheHeldCopyOnlyAfterTheGrace(t *testing.T) {
	t.Parallel()
	ns, _ := secretsNet(t, map[string]bool{"a": true}, "a", "b")
	a := ns[0]
	room := fileRoom(t, a.fnode, ns[1].fnode)
	id := strings.Repeat("ef", core.SecretIDHexLen/2)
	missing := strings.Repeat("0", core.IDHexLen)
	if err := a.m.HoldSecret(room, missing, id, []string{ns[1].id}, []byte("pw"), time.Hour); err != nil {
		t.Fatal(err)
	}
	a.tickSecrets()
	if !a.m.secrets.Holds(room, missing) {
		t.Fatal("zeroed a secret inside the grace for a carrier not yet stored")
	}
	a.advance(secretAbsentGrace + time.Second)
	a.tickSecrets()
	if a.m.secrets.Holds(room, missing) {
		t.Fatal("kept a secret with no carrying message")
	}
}

func TestAnAuthorKeepsTryingUntilExpiryWhenTheRecipientHasSecretsOff(t *testing.T) {
	t.Parallel()
	ns, ms := secretsNet(t, map[string]bool{"a": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	msg, id := sendCarrier(t, a, room, []*xnode{b}, "pw", 10*time.Minute)
	b.pullAll(room, a.fnode)
	last := 0
	for i := 0; i < 40; i++ {
		a.advance(secretsStep)
		a.tickSecrets()
		b.tickSecrets()
		last = ms.putsOf(a.id, b.id)
	}
	if last < 3 || last > 12 {
		t.Fatalf("expected bounded retries across the lifetime, got %d", last)
	}
	if b.m.secrets != nil || a.m.secrets.Holds(room, msg) {
		t.Fatalf("the author still holds the expired secret or the recipient holds one")
	}
	a.advance(time.Hour)
	a.tickSecrets()
	if ms.putsOf(a.id, b.id) != last {
		t.Fatal("kept pushing after expiry")
	}
	_ = id
}

func TestTwoTicksNeverRunTwoPutsForOneSecretAndMachine(t *testing.T) {
	t.Parallel()
	ns, ms := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	msg, id := sendCarrier(t, a, room, []*xnode{b}, "pw", time.Hour)
	b.pullAll(room, a.fnode)
	ms.gate, ms.started = make(chan struct{}), make(chan struct{}, 8)
	a.s.Tick(context.Background())
	<-ms.started
	a.s.Tick(context.Background())
	a.s.Tick(context.Background())
	close(ms.gate)
	a.s.Wait()
	if n := ms.putsOf(a.id, b.id); n != 1 {
		t.Fatalf("%d puts for one secret and machine", n)
	}
	if !heldBy(b, room, msg, id) {
		t.Fatal("not delivered")
	}
}

const secretsStep = 30 * time.Second

func TestAnUnlistedMemberStopsFetchingASecretAfterThreeNotHeldAnswers(t *testing.T) {
	t.Parallel()
	ns, ms := secretsNet(t, map[string]bool{"a": true, "b": true, "c": true}, "a", "b", "c")
	a, b, c := ns[0], ns[1], ns[2]
	room := fileRoom(t, a.fnode, b.fnode, c.fnode)
	sendCarrier(t, a, room, []*xnode{b}, "pw", time.Hour)
	c.pullAll(room, a.fnode)
	for i := 0; i < 10; i++ {
		c.advance(secretGetBackoffMax + time.Second)
		c.tickSecrets()
	}
	if n := ms.gets[c.id]; n != secretFetchMaxNotHeld {
		t.Fatalf("%d fetches, want %d", n, secretFetchMaxNotHeld)
	}
	c.s.mu.Lock()
	left := len(c.s.pending) + len(c.s.tries)
	c.s.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d pending or retry entries left after the last answer", left)
	}
}

func TestANotHeldStreakIsBrokenByAnyOtherOutcome(t *testing.T) {
	t.Parallel()
	ns, ms := secretsNet(t, map[string]bool{"a": true, "b": true, "c": true}, "a", "b", "c")
	a, b, c := ns[0], ns[1], ns[2]
	room := fileRoom(t, a.fnode, b.fnode, c.fnode)
	sendCarrier(t, a, room, []*xnode{b}, "pw", time.Hour)
	c.pullAll(room, a.fnode)
	ms.failGet = 3
	for i := 0; i < 10; i++ {
		c.advance(secretGetBackoffMax + time.Second)
		c.tickSecrets()
	}
	if n := ms.gets[c.id]; n != 5+1 {
		t.Fatalf("%d fetches, want 6: two not_held, a transport failure, then three more", n)
	}
}

func TestARetryAfterAboveTheBackoffCeilingIsHonoured(t *testing.T) {
	t.Parallel()
	ns, ms := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	sendCarrier(t, a, room, []*xnode{b}, "pw", 3*time.Hour)
	b.pullAll(room, a.fnode)
	ms.retryAfter = time.Hour
	a.tickSecrets()
	a.advance(secretPutBackoffMax + time.Minute)
	a.tickSecrets()
	if n := ms.putsOf(a.id, b.id); n != 1 {
		t.Fatalf("%d puts inside the retry-after", n)
	}
	a.advance(time.Hour)
	a.tickSecrets()
	if n := ms.putsOf(a.id, b.id); n != 2 {
		t.Fatalf("%d puts after the retry-after", n)
	}
}

func TestARecipientRemovedBeforeAWorkerDispatchesGetsNoPut(t *testing.T) {
	t.Parallel()
	ns, ms := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	sendCarrier(t, a, room, []*xnode{b}, "pw", time.Hour)
	b.pullAll(room, a.fnode)
	reached, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	a.s.m.testHook = func(p string) error {
		if p == "secrets:dispatch" {
			once.Do(func() { close(reached) })
			<-release
		}
		return nil
	}
	a.s.Tick(context.Background())
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("the worker never dispatched")
	}
	a.change(room, Change{Kind: core.EntryRemove, Target: b.id})
	close(release)
	a.s.Wait()
	a.s.m.testHook = nil
	if n := ms.putsOf(a.id, b.id); n != 0 {
		t.Fatalf("%d puts reached the transport after the removal", n)
	}
}

func runSecrets(t *testing.T, n *xnode) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		n.s.Run(ctx, time.Hour)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	select {
	case <-n.s.Started():
	case <-time.After(10 * time.Second):
		t.Fatal("startup discovery never finished")
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never happened: %s", what)
}

func TestAPullThatStoresACarrierWakesTheFetchWithoutWaitingForATick(t *testing.T) {
	t.Parallel()
	ns, ms := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	msg, id := sendCarrier(t, a, room, []*xnode{b}, "pw", time.Hour)
	runSecrets(t, b)
	b.pullAll(room, a.fnode)
	eventually(t, "the fetch", func() bool { return heldBy(b, room, msg, id) })
	if ms.putsOf(a.id, b.id) != 0 {
		t.Fatal("the author pushed though it never ticked")
	}
}

func TestARepairOnlyPullOfACarrierNeverHeldHandsItToDiscoveryAndItIsFetchedPromptly(t *testing.T) {
	t.Parallel()
	ns, _ := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "r", "b")
	a, r, b := ns[0], ns[1], ns[2]
	room := fileRoom(t, a.fnode, r.fnode, b.fnode)
	msg, id := sendCarrier(t, a, room, []*xnode{b}, "pw", 3*time.Hour)
	r.mustPull(room, a.pnode, PullOpts{})
	a.net.tamper = func(from, to string, resp *wire.PullResponse) {
		if to != r.id {
			return
		}
		for i, w := range resp.Page {
			if rec, err := core.ParseRecord(w); err == nil && rec.Body() != nil {
				resp.Page[i] = wireOf(rec.Header(), rec.Sig(), nil)
			}
		}
	}
	if _, err := b.pullFrom(room, r.pnode, PullOpts{}); err != nil {
		t.Fatal(err)
	}
	if h, ok := b.held(room, msg); !ok || h.Reason != store.ReasonMissing {
		t.Fatalf("stripped carrier: %+v %v", h, ok)
	}
	b.tickSecrets()
	a.net.tamper = nil
	if st := b.mustPull(room, a.pnode, PullOpts{}); st.Repaired != 1 || st.Stored != 0 {
		t.Fatalf("not a repair-only pull: %+v", st)
	}
	b.tickSecrets()
	if !heldBy(b, room, msg, id) {
		t.Fatal("the repaired carrier was not fetched")
	}
}

func TestARecipientThatRestartsFetchesAgainThroughTheStartupRead(t *testing.T) {
	t.Parallel()
	ns, ms := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	msg, id := sendCarrier(t, a, room, []*xnode{b}, "pw", time.Hour)
	b.pullAll(room, a.fnode)
	b.tickSecrets()
	if !heldBy(b, room, msg, id) {
		t.Fatal("not delivered")
	}
	b.s.Close()
	b.m.secrets = newSecretRAM()
	b.s = NewSecrets(b.r, memSecretLink{ms, b.id})
	t.Cleanup(b.s.Close)
	if heldBy(b, room, msg, id) {
		t.Fatal("restart kept the secret")
	}
	runSecrets(t, b)
	eventually(t, "the refetch", func() bool { return heldBy(b, room, msg, id) })
}

func TestACarrierBehindMoreThanTwoHundredFiftySixLaterMessagesIsStillFetched(t *testing.T) {
	t.Parallel()
	ns, ms := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	msg, id := sendCarrier(t, a, room, []*xnode{b}, "pw", time.Hour)
	for i := 0; i < 300; i++ {
		a.tick()
		if _, err := a.m.Send(context.Background(), Draft{Room: room, Agent: "alice", Text: fmt.Sprint("later ", i)}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 20; i++ {
		if st := b.mustPull(room, a.pnode, PullOpts{Offer: true}); st.Stored == 0 {
			break
		}
	}
	b.s.Close()
	b.m.secrets = newSecretRAM()
	b.s = NewSecrets(b.r, memSecretLink{ms, b.id})
	t.Cleanup(b.s.Close)
	if heldBy(b, room, msg, id) {
		t.Fatal("restart kept the secret")
	}
	runSecrets(t, b)
	eventually(t, "the old carrier fetched by the startup read alone", func() bool { return heldBy(b, room, msg, id) })
}

func TestACarrierWithdrawnBeforeTheRecipientHeldItLeavesNoPendingOrRetryState(t *testing.T) {
	t.Parallel()
	ns, _ := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	msg, id := sendCarrier(t, a, room, []*xnode{b}, "pw", time.Hour)
	b.pullAll(room, a.fnode)
	b.net.down[a.id] = true
	b.tickSecrets()
	b.net.down[a.id] = false
	b.s.mu.Lock()
	known := len(b.s.pending) == 1 && len(b.s.tries) == 1
	b.s.mu.Unlock()
	if !known {
		t.Fatal("the fetch was not pending and retrying")
	}
	a.tick()
	if _, err := a.m.Withdraw(context.Background(), room, "alice", msg); err != nil {
		t.Fatal(err)
	}
	b.pullAll(room, a.fnode)
	b.tickSecrets()
	b.s.mu.Lock()
	left := len(b.s.pending) + len(b.s.tries)
	b.s.mu.Unlock()
	if left != 0 {
		t.Fatalf("pending and retry state left %d", left)
	}
	b.s.found(room, []store.SecretCarrier{{Msg: msg, Author: a.id, ID: id, Created: b.m.now()}})
	b.s.Pump(context.Background())
	b.s.Wait()
	b.s.mu.Lock()
	again := len(b.s.pending)
	b.s.mu.Unlock()
	if again != 0 || heldBy(b, room, msg, id) {
		t.Fatal("a withdrawn carrier came back")
	}
}

func TestThePendingSetKeepsTheNewestCarriersWhenItIsFull(t *testing.T) {
	t.Parallel()
	ns, _ := secretsNet(t, map[string]bool{"a": true}, "a", "b")
	a := ns[0]
	base := a.m.now()
	a.s.mu.Lock()
	for i := 0; i < secretMaxPending+5; i++ {
		k := secretKey{Room: "r", Msg: fmt.Sprintf("%064d", i), ID: "x"}
		a.s.pending[k] = pendingFetch{author: "b", created: base.Add(time.Duration(i) * time.Second)}
	}
	a.s.capPendingLocked()
	n := len(a.s.pending)
	_, oldest := a.s.pending[secretKey{Room: "r", Msg: fmt.Sprintf("%064d", 0), ID: "x"}]
	_, newest := a.s.pending[secretKey{Room: "r", Msg: fmt.Sprintf("%064d", secretMaxPending+4), ID: "x"}]
	a.s.mu.Unlock()
	if n != secretMaxPending || oldest || !newest {
		t.Fatalf("size %d, oldest kept %v, newest kept %v", n, oldest, newest)
	}
}

func TestAFreedSlotWakesTheRoomOfItsJob(t *testing.T) {
	t.Parallel()
	ns, _ := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	sendCarrier(t, a, room, []*xnode{b}, "pw", time.Hour)
	a.s.mu.Lock()
	clear(a.s.dirty)
	a.s.mu.Unlock()
	a.s.Tick(context.Background())
	a.s.Wait()
	a.s.mu.Lock()
	woken := a.s.dirty[room]
	a.s.mu.Unlock()
	if !woken {
		t.Fatal("a finished transfer did not wake its room")
	}
}

func TestAGetWorkerRechecksTheCarrierBeforeItCallsTheTransport(t *testing.T) {
	t.Parallel()
	ns, ms := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	msg, _ := sendCarrier(t, a, room, []*xnode{b}, "pw", time.Hour)
	b.pullAll(room, a.fnode)
	reached, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	b.s.m.testHook = func(p string) error {
		if p == "secrets:dispatch" {
			once.Do(func() { close(reached) })
			<-release
		}
		return nil
	}
	b.s.Tick(context.Background())
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("the worker never dispatched")
	}
	a.tick()
	if _, err := a.m.Withdraw(context.Background(), room, "alice", msg); err != nil {
		t.Fatal(err)
	}
	b.pullAll(room, a.fnode)
	close(release)
	b.s.Wait()
	b.s.m.testHook = nil
	ms.mu.Lock()
	n := ms.gets[b.id]
	ms.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d fetches reached the transport after the withdrawal", n)
	}
}

func TestAWithdrawalClearsPendingAndRetryStateEvenInsideALongRetryAfter(t *testing.T) {
	t.Parallel()
	ns, ms := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	msg, _ := sendCarrier(t, a, room, []*xnode{b}, "pw", 3*time.Hour)
	b.pullAll(room, a.fnode)
	ms.mu.Lock()
	ms.getRetryAfter = time.Hour
	ms.mu.Unlock()
	b.tickSecrets()
	b.s.mu.Lock()
	known := len(b.s.pending) == 1 && len(b.s.tries) == 1
	b.s.mu.Unlock()
	if !known {
		t.Fatal("the fetch was not pending and backing off")
	}
	a.tick()
	if _, err := a.m.Withdraw(context.Background(), room, "alice", msg); err != nil {
		t.Fatal(err)
	}
	b.pullAll(room, a.fnode)
	b.s.Pump(context.Background())
	b.s.Wait()
	b.s.mu.Lock()
	left := len(b.s.pending) + len(b.s.tries)
	b.s.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d pending or retry entries survived the wake", left)
	}
}

func TestTheFinishedSetKeepsTheNewestWindowsWhenItIsFull(t *testing.T) {
	t.Parallel()
	ns, _ := secretsNet(t, map[string]bool{"a": true}, "a", "b")
	a := ns[0]
	base := a.m.now()
	a.s.mu.Lock()
	for i := 0; i < secretMaxPending+5; i++ {
		k := secretKey{Room: "r", Msg: fmt.Sprintf("%064d", i), ID: "x"}
		a.s.pending[k] = pendingFetch{author: "b", created: base.Add(time.Duration(i) * time.Second)}
		a.s.retireLocked(k)
	}
	n, p := len(a.s.finished), len(a.s.pending)
	_, oldest := a.s.finished[secretKey{Room: "r", Msg: fmt.Sprintf("%064d", 0), ID: "x"}]
	a.s.mu.Unlock()
	if n != secretMaxPending || p != 0 || oldest {
		t.Fatalf("finished %d, pending %d, oldest kept %v", n, p, oldest)
	}
}
