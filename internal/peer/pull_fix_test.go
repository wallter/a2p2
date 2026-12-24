package peer

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/wire"
)

func set[T any](t *testing.T, p *T, v T) {
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}

type stubPull struct {
	countH
	release chan struct{}
	entered chan struct{}
	served  atomic.Int64
}

func (h *stubPull) Serve(ctx context.Context, _ string, q *wire.PullRequest) (*wire.PullResponse, error) {
	if q.WaitMS == 0 {
		h.entered <- struct{}{}
		select {
		case <-h.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	h.served.Add(1)
	return &wire.PullResponse{V: wire.PullVersion, Same: true, Log: wire.PullLog{Heads: q.Log.Heads}}, nil
}

var (
	tRoom = "r_" + strings.Repeat("ab", 16)
	tHead = strings.Repeat("1", 64)
)

func openingJSON(waitMS int64) []byte {
	extra := ""
	if waitMS > 0 {
		extra = fmt.Sprintf(`,"wait_ms":%d`, waitMS)
	}
	return []byte(fmt.Sprintf(`{"v":3,"room":%q,"sum":%q,"log":{"heads":[%q]}%s}`, tRoom, strings.Repeat("0", 96), tHead, extra))
}

func wantPullError(t *testing.T, what string, status int, body []byte, h map[string][]string, code string) {
	t.Helper()
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) != nil || e.Error != code {
		t.Fatalf("%s: status %d body %q, want %s", what, status, body, code)
	}
	if (status == 429 || status == 503) && len(h["Retry-After"]) == 0 {
		t.Fatalf("%s: no Retry-After", what)
	}
}

func TestOverTLSARequesterOverItsRateIsRefusedBeforeItsBodyIsRead(t *testing.T) {
	set(t, &pullRateBurst, 1)
	set(t, &pullRatePerSec, 0.001)
	a, b := newPM(t, "alice", true), newPM(t, "bob", false)
	if st, _, _ := rawPost(t, b.id, a, []byte("not json"), -1); st != 400 {
		t.Fatalf("first: %d", st)
	}
	st, body, h := rawPost(t, b.id, a, []byte("not json"), -1)
	if st != 429 {
		t.Fatalf("second: %d, want 429", st)
	}
	wantPullError(t, "second", st, body, h, wire.CodeRateLimited)
}

func TestOverTLSAWaitingPullCountsAgainstTheConcurrencyLimitUntilItIsHeld(t *testing.T) {
	set(t, &pullConcurrent, 1)
	a, b := newPM(t, "alice", false), newPM(t, "bob", false)
	h := &stubPull{release: make(chan struct{}), entered: make(chan struct{}, 1)}
	a.addr = serve(t, a.id, h, nil)
	busy := make(chan int, 1)
	go func() { st, _, _ := rawPost(t, b.id, a, openingJSON(0), -1); busy <- st }()
	<-h.entered
	st, body, hd := rawPost(t, b.id, a, openingJSON(1000), -1)
	close(h.release)
	if st != 429 {
		t.Fatalf("a waiting pull beside a busy request: %d, want 429", st)
	}
	wantPullError(t, "concurrent", st, body, hd, wire.CodeRateLimited)
	if st := <-busy; st != 200 {
		t.Fatalf("the first: %d", st)
	}
}

func TestOverTLSAHeldPullGivesUpItsConcurrencySlot(t *testing.T) {
	set(t, &pullConcurrent, 1)
	a, b := newPM(t, "alice", true), newPM(t, "bob", false)
	r1, r2 := group(t, a, b), group(t, a, b)
	held := a.x.NextHold(r1, b.node())
	ctx, cancel := context.WithCancel(bg)
	done := make(chan struct{})
	defer func() { cancel(); <-done }()
	go func() {
		defer close(done)
		_, _ = b.x.Pull(ctx, r1, a.node(), node.PullOpts{WaitMS: 60000})
	}()
	<-held
	if _, err := b.pull(r2, a, node.PullOpts{}); err != nil {
		t.Fatalf("a short request beside a held one: %v", err)
	}
}

func TestOverTLSTheGuardRefusesAPullRequestWithThePullError(t *testing.T) {
	set(t, &rateBurst, 1)
	set(t, &ratePerSec, 0.001)
	a, b := newPM(t, "alice", true), newPM(t, "bob", false)
	rawPost(t, b.id, a, openingJSON(0), -1)
	st, body, h := rawPost(t, b.id, a, openingJSON(0), -1)
	if st != 429 {
		t.Fatalf("status %d", st)
	}
	wantPullError(t, "guard", st, body, h, wire.CodeRateLimited)
}

func TestOverTLSShuttingDownReleasesAHeldPullAtOnce(t *testing.T) {
	t.Parallel()
	a, b := newPM(t, "alice", false), newPM(t, "bob", false)
	a.h = &pullH{}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	a.addr = ln.Addr().String()
	a.x = node.NewExchange(a.r, a.cl, node.ExchangeOpts{Book: a.book, Addrs: func() []string { return []string{a.addr} }})
	a.h.x.Store(a.x)
	ctx, cancel := context.WithCancel(bg)
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, ln, a.id, a.h) }()
	room := group(t, a, b)
	held := a.x.NextHold(room, b.node())
	got := make(chan error, 1)
	go func() {
		_, err := b.pull(room, a, node.PullOpts{WaitMS: 60000})
		got <- err
	}()
	<-held
	start := time.Now()
	cancel()
	select {
	case err := <-got:
		if err == nil {
			t.Fatal("answered as if nothing happened")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("never released")
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("released %v after shutdown began", took)
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}

func TestOverTLSAStalledFirstAddressGivesTheNextAttemptToTheSecond(t *testing.T) {

	set(t, &pullTimeout, atLeast(300*time.Millisecond, 20, linkTime(t)))
	set(t, &pullTLSTimeout, max(pullTLSTimeout, 2*pullTimeout))
	a, b := newPM(t, "alice", true), newPM(t, "bob", false)
	room := group(t, a, b)
	stall, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stall.Close() })
	go func() {
		for {
			c, err := stall.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { c.Close() })
		}
	}()
	b.book.Replace(a.node(), []string{stall.Addr().String(), a.addr}, time.Now())
	b.book.Worked(a.node(), stall.Addr().String())
	if got := b.book.Addrs(a.node()); got[0] != stall.Addr().String() {
		t.Fatalf("addresses: %v", got)
	}
	if _, err := b.pull(room, a, node.PullOpts{}); err == nil {
		t.Fatal("the stalled address answered")
	}
	if _, err := b.pull(room, a, node.PullOpts{}); err != nil {
		t.Fatalf("the next attempt: %v", err)
	}
}

func TestOverTLSDialsToUnverifiedAddressesShareOneBudget(t *testing.T) {
	t.Parallel()
	var accepted atomic.Int64
	b := newPM(t, "bob", false)
	var peers []string
	for i := 0; i < 3; i++ {
		peer := newID(t).NodeID()
		peers = append(peers, peer)
		var addrs []string
		for j := 0; j < wire.MaxAddrs; j++ {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { ln.Close() })
			go func() {
				for {
					c, err := ln.Accept()
					if err != nil {
						return
					}
					accepted.Add(1)
					c.Close()
				}
			}()
			addrs = append(addrs, ln.Addr().String())
		}
		b.book.Replace(peer, addrs, time.Now())
	}
	for _, p := range peers {
		_, _ = b.cl.Pull(bg, p, &wire.PullRequest{V: wire.PullVersion, Room: tRoom, Sum: strings.Repeat("0", 96),
			Log: wire.PullLog{Heads: []string{tHead}}})
	}
	if n := accepted.Load(); n > 9 {
		t.Fatalf("%d dials to unverified addresses at once", n)
	}
}
