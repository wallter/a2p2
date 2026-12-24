package node

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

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

func TestClosingTheExchangeReleasesEveryHeldPullAtOnce(t *testing.T) {
	t.Parallel()
	a, b, _, room := pairWithHistory(t)
	b.mustPull(room, a, PullOpts{})
	a.x.after = func(time.Duration) <-chan time.Time { return nil }
	done := heldPull(t, a, b, room)
	a.x.Close()
	select {
	case err := <-done:
		var pe *wire.PullError
		if !errors.As(err, &pe) || pe.Status != 503 {
			t.Fatalf("released with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("still held after Close")
	}
	_, err := b.x.Pull(context.Background(), room, a.id, PullOpts{WaitMS: 1000})
	var pe *wire.PullError
	if !errors.As(err, &pe) || pe.Status != 503 {
		t.Fatalf("a request after Close: %v", err)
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
