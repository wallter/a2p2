package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

var testBudget = ShortBudget{Interval: 2 * time.Second, Burst: 10}

var shortPaths = map[*Store]string{}

// reopen opens s's file again, as a restart does.
func reopen(t *testing.T, s *Store) *Store {
	t.Helper()
	s2, err := Open(shortPaths[s])
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s2.Close() })
	return s2
}

func shortStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	s, path := openTest(t)
	shortPaths[s] = path
	ctx := context.Background()
	if _, err := s.CreateLogRoom(ctx, logRoom, "team", testCreate(t), nil, t0); err != nil {
		t.Fatal(err)
	}
	return s, ctx
}

func shortInvite(n int) Invite {
	return Invite{SecretHash: fmt.Sprintf("%064x", n), Secret: fmt.Sprintf("%032x", n+1), Room: logRoom, Role: "member",
		Created: t0, Expires: t0.Add(30 * time.Minute)}
}

func fixedDraw(codes ...string) func() string {
	return func() string {
		c := codes[0]
		if len(codes) > 1 {
			codes = codes[1:]
		}
		return c
	}
}

// Issuing is one transaction: a drawn code another invite holds is drawn
// again, at most 8 times; at most 16 codes are live.
//
// PROTOCOL 5 (short codes)
func TestShortInviteIssueDrawsAgainAndCapsLiveCodes(t *testing.T) {
	s, ctx := shortStore(t)
	exp := t0.Add(10 * time.Minute)
	code, err := s.CreateShortInvite(ctx, shortInvite(0), []string{"a:1"}, exp, fixedDraw("AAAAAA"))
	if err != nil || code != "AAAAAA" {
		t.Fatalf("issue: %q %v", code, err)
	}
	code, err = s.CreateShortInvite(ctx, shortInvite(1), []string{"a:1"}, exp, fixedDraw("AAAAAA", "AAAAAA", "BBBBBB"))
	if err != nil || code != "BBBBBB" {
		t.Fatalf("collision: %q %v", code, err)
	}
	if _, err := s.CreateShortInvite(ctx, shortInvite(2), nil, exp, fixedDraw("AAAAAA")); !errors.Is(err, ErrCodeCollision) {
		t.Fatalf("eight collisions: %v", err)
	}
	if _, err := s.GetInvite(ctx, shortInvite(2).SecretHash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a failed issue left its invite: %v", err)
	}
	for i := 3; i < 3+MaxLiveCodes-2; i++ {
		if _, err := s.CreateShortInvite(ctx, shortInvite(i), nil, exp, fixedDraw(fmt.Sprintf("C%05d", i))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CreateShortInvite(ctx, shortInvite(99), nil, exp, fixedDraw("ZZZZZZ")); !errors.Is(err, ErrTooManyCodes) {
		t.Fatalf("17th live code: %v", err)
	}
	// A cancelled code is no longer live.
	if _, err := s.CancelShortCode(ctx, "AAAAAA", "cancelled", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateShortInvite(ctx, shortInvite(99), nil, exp, fixedDraw("AAAAAA", "ZZZZZZ")); err != nil {
		t.Fatalf("after a cancel: %v", err)
	}
	inv, err := s.GetInvite(ctx, shortInvite(99).SecretHash)
	if err != nil || inv.Code != "ZZZZZZ" {
		t.Fatalf("a cancelled code was reused: %+v %v", inv, err)
	}
	// The unique index holds against any write.
	if _, err := s.db.Exec(`UPDATE room_invites SET code = 'BBBBBB' WHERE code = 'ZZZZZZ'`); err == nil {
		t.Fatal("two invites hold one code")
	}
}

// Resolve, in one transaction: charge, look up, check both expiries,
// bind, mark used; the bound key alone gets the answer again; the charge
// is kept whatever the outcome, and across a reopen.
//
// PROTOCOL 5 (short codes)
func TestShortResolveBindsChargesAndAnswersOnlyTheBoundKeyAgain(t *testing.T) {
	s, ctx := shortStore(t)
	kb, kc := nodeOf(testKey("b")), nodeOf(testKey("c"))
	if _, err := s.CreateShortInvite(ctx, shortInvite(0), []string{"a:1", "b:2"}, t0.Add(10*time.Minute), fixedDraw("K7Q4MX")); err != nil {
		t.Fatal(err)
	}
	now := t0.Add(time.Minute)
	res, _, err := s.ResolveShortCode(ctx, "K7Q4MX", kb, []byte("pub"), at(now), testBudget)
	if err != nil || res.Again || res.Invite.BoundKey != kb || !res.Invite.CodeUsed || res.Invite.Secret == "" ||
		strings.Join(res.Addrs, ",") != "a:1,b:2" {
		t.Fatalf("resolve: %+v %v", res, err)
	}
	if res, _, err = s.ResolveShortCode(ctx, "K7Q4MX", kb, nil, at(now), testBudget); err != nil || !res.Again {
		t.Fatalf("again: %+v %v", res, err)
	}
	if _, _, err := s.ResolveShortCode(ctx, "K7Q4MX", kc, nil, at(now), testBudget); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other key: %v", err)
	}
	if _, _, err := s.ResolveShortCode(ctx, "ZZZZZZ", kb, nil, at(now), testBudget); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	// Four charged at now: six more, then the budget is spent.
	for i := range 6 {
		if _, _, err := s.ResolveShortCode(ctx, "ZZZZZZ", kb, nil, at(now), testBudget); !errors.Is(err, ErrNotFound) {
			t.Fatalf("candidate %d: %v", i, err)
		}
	}
	_, wait, err := s.ResolveShortCode(ctx, "ZZZZZZ", kb, nil, at(now), testBudget)
	if !errors.Is(err, ErrShortBudget) || wait <= 0 || wait > 2*time.Second {
		t.Fatalf("budget: %v %v", wait, err)
	}
	s2 := reopen(t, s)
	if _, _, err := s2.ResolveShortCode(ctx, "ZZZZZZ", kb, nil, at(now), testBudget); !errors.Is(err, ErrShortBudget) {
		t.Fatalf("a reopen refilled the budget: %v", err)
	}
	if _, _, err := s2.ResolveShortCode(ctx, "ZZZZZZ", kb, nil, at(now.Add(2*time.Second)), testBudget); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after the interval: %v", err)
	}
	if _, _, err := s2.ResolveShortCode(ctx, "K7Q4MX", kb, nil, at(t0.Add(10*time.Minute)), testBudget); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after the code's life: %v", err)
	}
}

// A cancel kills the code and revokes its invite at once; a used code
// whose request waits is killed and reported.
func TestShortCancel(t *testing.T) {
	s, ctx := shortStore(t)
	kb := nodeOf(testKey("b"))
	exp := t0.Add(10 * time.Minute)
	for i, c := range []string{"AAAAAA", "BBBBBB"} {
		if _, err := s.CreateShortInvite(ctx, shortInvite(i), nil, exp, fixedDraw(c)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CancelShortCode(ctx, "AAAAAA", "gone", t0); err != nil {
		t.Fatal(err)
	}
	inv, _ := s.GetInvite(ctx, shortInvite(0).SecretHash)
	if inv.State != InviteRevoked || inv.Secret != "" || !inv.CodeUsed || inv.CodeExpires.After(t0) {
		t.Fatalf("cancelled: %+v", inv)
	}
	if _, _, err := s.ResolveShortCode(ctx, "AAAAAA", kb, nil, at(t0), testBudget); !errors.Is(err, ErrNotFound) {
		t.Fatalf("resolve after cancel: %v", err)
	}
	if _, err := s.CancelShortCode(ctx, "CCCCCC", "gone", t0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	// Accepted: the code dies, the invite is reported, not revoked.
	if _, _, err := s.ResolveShortCode(ctx, "BBBBBB", kb, nil, at(t0), testBudget); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenInvite(ctx, shortInvite(1).SecretHash, kb, nil, "bee", nil, memberTerms, func() time.Time { return t0 }); err != nil {
		t.Fatal(err)
	}
	q := Request{ID: "q_1", Kind: "add", Action: "admit", Room: logRoom, Node: kb, Name: "bee", Created: t0}
	if err := s.AcceptInvite(ctx, shortInvite(1).SecretHash, kb, nil, "bee", nil, memberTerms, q, func() time.Time { return t0 }); err != nil {
		t.Fatal(err)
	}
	// Accepted, its request waiting: the invite is revoked and the
	// request fails in the same transaction (review: an open
	// confirmation screen cannot approve it).
	if _, err := s.CancelShortCode(ctx, "BBBBBB", "gone", t0); err != nil {
		t.Fatalf("cancel accepted: %v", err)
	}
	if inv, _ = s.GetInvite(ctx, shortInvite(1).SecretHash); inv.State != InviteRevoked || !inv.CodeUsed ||
		inv.CodeExpires.After(t0) || inv.RequestState != RequestFailed {
		t.Fatalf("after: %+v", inv)
	}
	if _, err := s.CancelShortCode(ctx, "BBBBBB", "gone", t0); !errors.Is(err, ErrInviteState) {
		t.Fatalf("cancel again: %v", err)
	}
}

// A clock set back cannot revive expired codes nor lift the cap: a code
// whose life ended at the latest time seen is retired for good, and no
// code resolves at a time before its invite was made.
//
// Review of D83 (clock rollback)
func TestShortCodesExpiredOnceStayDeadWhenTheClockGoesBack(t *testing.T) {
	s, ctx := shortStore(t)
	kb := nodeOf(testKey("b"))
	for i := range MaxLiveCodes {
		if _, err := s.CreateShortInvite(ctx, shortInvite(i), nil, t0.Add(10*time.Minute), fixedDraw(fmt.Sprintf("A%05d", i))); err != nil {
			t.Fatal(err)
		}
	}
	later := t0.Add(11 * time.Minute)
	for i := range MaxLiveCodes {
		inv := shortInvite(100 + i)
		inv.Created, inv.Expires = later, later.Add(30*time.Minute)
		if _, err := s.CreateShortInvite(ctx, inv, nil, later.Add(10*time.Minute), fixedDraw(fmt.Sprintf("B%05d", i))); err != nil {
			t.Fatal(err)
		}
	}
	// The clock is put back: the first batch stays dead; the second does
	// not resolve before its invites were made; no new code is issued
	// past the cap.
	if _, _, err := s.ResolveShortCode(ctx, "A00000", kb, nil, at(t0.Add(time.Minute)), testBudget); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired code after the clock went back: %v", err)
	}
	if _, _, err := s.ResolveShortCode(ctx, "B00000", kb, nil, at(t0.Add(time.Minute)), testBudget); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a code before its invite was made: %v", err)
	}
	inv := shortInvite(999)
	inv.Created, inv.Expires = t0.Add(time.Minute), t0.Add(31*time.Minute)
	if _, err := s.CreateShortInvite(ctx, inv, nil, t0.Add(11*time.Minute), fixedDraw("C00000")); !errors.Is(err, ErrTooManyCodes) {
		t.Fatalf("past the cap after the clock went back: %v", err)
	}
	if _, _, err := s.ResolveShortCode(ctx, "B00001", kb, nil, at(later.Add(time.Minute)), testBudget); err != nil {
		t.Fatalf("a live code: %v", err)
	}
}

func at(t time.Time) func() time.Time { return func() time.Time { return t } }

// Two keys racing for one unused code: exactly one is given it, and the
// binding is the winner's.
func TestShortResolveRaceBindsOneKey(t *testing.T) {
	s, ctx := shortStore(t)
	if _, err := s.CreateShortInvite(ctx, shortInvite(0), []string{"a:1"}, t0.Add(10*time.Minute), fixedDraw("K7Q4MX")); err != nil {
		t.Fatal(err)
	}
	keys := []string{nodeOf(testKey("b")), nodeOf(testKey("c")), nodeOf(testKey("d")), nodeOf(testKey("e"))}
	won := make(chan string, len(keys))
	var wg sync.WaitGroup
	for _, k := range keys {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := s.ResolveShortCode(ctx, "K7Q4MX", k, nil, at(t0), testBudget); err == nil {
				won <- k
			} else if !errors.Is(err, ErrNotFound) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	close(won)
	var winners []string
	for k := range won {
		winners = append(winners, k)
	}
	inv, _ := s.GetInvite(ctx, shortInvite(0).SecretHash)
	if len(winners) != 1 || inv.BoundKey != winners[0] {
		t.Fatalf("winners %v, bound %s", winners, inv.BoundKey)
	}
}
