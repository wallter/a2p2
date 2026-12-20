package node

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

func TestSourceGroupKeysIPv4ByAddressAndIPv6BySlash64(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"198.51.100.7:4000":          "198.51.100.7",
		"198.51.100.7":               "198.51.100.7",
		"[::ffff:198.51.100.7]:4000": "198.51.100.7",
		"[2001:db8:1:2::1]:7423":     "2001:db8:1:2::/64",
		"[2001:db8:1:2:ffff::9]:1":   "2001:db8:1:2::/64",
		"2001:db8:1:3::1":            "2001:db8:1:3::/64",
		"[fe80::1%en0]:7423":         "fe80::/64",
		"not an address":             "not an address",
	} {
		if got := SourceGroup(in); got != want {
			t.Errorf("SourceGroup(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUnknownHashPollsFromOneSlash64DoNotRefuseOtherJoiners(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	ctx := context.Background()
	tok := a.invite(room, RoleMember, false)
	j := b.joiner(jn)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	s := jn.srv[a.r]
	for i := 0; i < 5000; i++ {
		src := fmt.Sprintf("[2001:db8:1:2::%x]:7423", i+1)
		learnHandle(s, ctx, b, src, []byte(fmt.Sprintf(`{"v":3,"op":"poll","invite":"%096x"}`, i+1)))
	}
	unknown := []byte(fmt.Sprintf(`{"v":3,"op":"poll","invite":"%096x"}`, 99999))
	if rp := learnHandle(s, ctx, b, "[2001:db8:1:2::ffff]:7423", unknown); rp.Status != http.StatusTooManyRequests {
		t.Fatalf("the /64 that spent its budget: %d", rp.Status)
	}
	poll := []byte(`{"v":3,"op":"poll","invite":"` + secretHash(mustToken(t, tok).Secret) + `"}`)
	for _, src := range []string{"198.51.100.9:7423", "[2001:db8:9::1]:7423"} {
		if rp := learnHandle(s, ctx, b, src, poll); rp.Status != http.StatusAccepted || !strings.Contains(string(rp.Body), JoinStateAccepted) {
			t.Fatalf("an honest resume by hash from %s: %d %s", src, rp.Status, rp.Body)
		}
	}

	for i := 0; i <= unknownPolls; i++ {
		if rp := learnHandle(s, ctx, b, "198.51.100.10:7423", poll); rp.Status != http.StatusAccepted {
			t.Fatalf("resume %d by hash: %d", i, rp.Status)
		}
	}
}

func TestAResumeByHashFromASlash64ThatSpentItsUnknownBudgetIsAnswered(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	ctx := context.Background()
	tok := a.invite(room, RoleMember, false)
	j := b.joiner(jn)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	s := jn.srv[a.r]
	for i := 0; i <= unknownPolls; i++ {
		learnHandle(s, ctx, b, "[2001:db8:1:2::1]:7423", []byte(fmt.Sprintf(`{"v":3,"op":"poll","invite":"%096x"}`, i+1)))
	}
	poll := []byte(`{"v":3,"op":"poll","invite":"` + secretHash(mustToken(t, tok).Secret) + `"}`)
	if rp := learnHandle(s, ctx, b, "[2001:db8:1:2::2]:7423", poll); rp.Status != http.StatusAccepted {
		t.Fatalf("a resume by hash from the /64 that spent its budget: %d %s", rp.Status, rp.Body)
	}
}

func TestUnknownHashPollsInFlightTogetherSpendNoMoreThanTheBudget(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	s := NewJoinServer(a.r)
	const n = 3 * unknownPolls
	var lookups atomic.Int64
	arrived := make(chan struct{})
	var once sync.Once
	get := s.getInvite
	s.getInvite = func(ctx context.Context, h string) (store.Invite, error) {
		if lookups.Add(1) == n {
			once.Do(func() { close(arrived) })
		}
		select {
		case <-arrived:
		case <-time.After(300 * time.Millisecond):
		}
		return get(ctx, h)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	for i := 0; i < n; i++ {
		wg.Go(func() {
			rp := learnHandle(s, context.Background(), b, "198.51.100.7:4000", []byte(fmt.Sprintf(`{"v":3,"op":"poll","invite":"%096x"}`, i+1)))
			mu.Lock()
			codes[rp.Status]++
			mu.Unlock()
		})
	}
	wg.Wait()
	if codes[http.StatusForbidden] != unknownPolls || codes[http.StatusTooManyRequests] != n-unknownPolls {
		t.Fatalf("%d polls in flight together were answered %v, the budget is %d", n, codes, unknownPolls)
	}
}

func TestAnAcceptAnswered429IsSentAgainAfterTheStatedDelay(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	ctx := context.Background()
	tok := a.invite(room, RoleMember, false)
	j := b.joiner(jn)
	b.preview(j, tok)
	jn.mu.Lock()
	s := jn.srv[a.r]
	jn.mu.Unlock()
	open := []byte(`{"v":3,"op":"open","name":"b",` + cred(mustToken(t, tok), b.id) + `}`)
	for i := 1; i < OpensPerMinute; i++ {
		if rp := learnHandle(s, ctx, b, "src-b", open); rp.Status != http.StatusOK {
			t.Fatalf("open %d: %d %s", i, rp.Status, rp.Body)
		}
	}
	if rp := learnHandle(s, ctx, b, "src-b", open); rp.Status != http.StatusTooManyRequests {
		t.Fatalf("the key's budget is not spent: %d", rp.Status)
	}
	start := *clock
	if o := b.accept(j, tok, 0); o.State != JoinStateAccepted {
		t.Fatalf("accept after a 429: %+v", o)
	}
	if waited := clock.Sub(start); waited <= 0 || waited > time.Minute {
		t.Fatalf("the joiner waited %s", waited)
	}
}
