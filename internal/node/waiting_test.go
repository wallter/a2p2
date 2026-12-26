package node

import (
	"context"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func TestASecondWaitingPullFromOnePeerReleasesTheFirst(t *testing.T) {
	t.Parallel()
	a, b, _, room := pairWithHistory(t)
	b.mustPull(room, a, PullOpts{})
	a.x.after = func(time.Duration) <-chan time.Time { return nil }
	first := heldPull(t, a, b, room)
	select {
	case err := <-first:
		t.Fatalf("the first returned on its own: %v", err)
	default:
	}
	second := a.x.NextHold(room, b.id)
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	defer func() { cancel(); <-stopped }()
	go func() {
		defer close(stopped)
		_, _ = b.x.Pull(ctx, room, a.id, PullOpts{WaitMS: 60000})
	}()
	<-second
	select {
	case err := <-first:
		if err != nil {
			t.Fatalf("the first, released: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the first waiting pull was not released")
	}
}

func TestAWriteInOneRoomWakesOnlyThatRoomsWaitingPulls(t *testing.T) {
	t.Parallel()
	var w roomWakes
	r1, r2 := w.wait("r1"), w.wait("r2")
	w.touch("r2")
	select {
	case <-r1:
		t.Fatal("r1 woken by a write in r2")
	default:
	}
	select {
	case <-r2:
	default:
		t.Fatal("r2 not woken")
	}
	clock := lclock()
	net := newMemNet()
	a := newPNode(t, net, "a", newLNode(t, "a", clock))
	b := newPNode(t, net, "b", newLNode(t, "b", clock))
	one, two := a.create("one"), a.create("two")
	for _, room := range []string{one, two} {
		a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
		b.pin(room, a.lnode)
		b.pull(room, a.lnode)
		b.mustPull(room, a, PullOpts{})
	}
	a.register("alice")
	wake := a.m.wakes.wait(one)
	a.send(two, "alice", "elsewhere")
	select {
	case <-wake:
		t.Fatal("a write in room two woke room one")
	default:
	}
	a.send(one, "alice", "here")
	select {
	case <-wake:
	default:
		t.Fatal("a write in room one did not wake it")
	}
}

func heldPull(t *testing.T, a, b *pnode, room string) <-chan error {
	t.Helper()
	registered := a.x.NextHold(room, b.id)
	done := make(chan error, 1)
	go func() {
		_, err := b.x.Pull(context.Background(), room, a.id, PullOpts{WaitMS: 60000})
		done <- err
	}()
	select {
	case <-registered:
	case err := <-done:
		t.Fatalf("answered without a hold: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("never held")
	}
	return done
}

func TestAHeldAnswerIsBuiltAgainAtReleaseEvenWithNoWrite(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	a.send(room, "alice", "soon gone")
	b.mustPull(room, a, PullOpts{})
	timeout := make(chan time.Time)
	a.x.after = func(time.Duration) <-chan time.Time { return timeout }
	var released *wire.PullResponse
	net.tamper = func(from, to string, resp *wire.PullResponse) {
		if from == b.id && released == nil {
			released = resp
		}
	}
	done := heldPull(t, a, b, room)
	*a.clock = a.clock.Add(store.Retention + time.Minute)
	close(timeout)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	fresh := *opening(t, net)
	fresh.WaitMS, fresh.Push = 0, false
	want, err := a.x.Serve(context.Background(), b.id, &fresh)
	if err != nil {
		t.Fatal(err)
	}
	if released == nil || released.Same != want.Same || released.Sum != want.Sum {
		t.Fatalf("released %+v, a fresh answer %+v", released, want)
	}
}

func TestAHeldPullForARoomJoinedAgainWithoutThePeerIsRefusedAsNotAMember(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	b.mustPull(room, a, PullOpts{})
	ws, err := a.r.Offer(room)
	if err != nil {
		t.Fatal(err)
	}
	q := opening(t, net)
	built, err := a.x.serve(context.Background(), b.id, q)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.r.Leave(context.Background(), room); err != nil {
		t.Fatal(err)
	}
	if _, err := a.r.PinRoom(context.Background(), ws[0]); err != nil {
		t.Fatal(err)
	}
	_, err = a.x.release(context.Background(), b.id, q, built)
	if !isNotMember(err) {
		t.Fatalf("released with %v, want not_member", err)
	}
}

func opening(t *testing.T, net *memNet) *wire.PullRequest {
	t.Helper()
	net.mu.Lock()
	defer net.mu.Unlock()
	for i := len(net.heard) - 1; i >= 0; i-- {
		if net.heard[i].Sum != "" {
			return net.heard[i]
		}
	}
	t.Fatal("no opening request")
	return nil
}
