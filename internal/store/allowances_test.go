package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"
)

var errRule = errors.New("the rule says no")

func yes(AllowanceFacts) error { return nil }
func no(AllowanceFacts) error  { return errRule }

func freePlace(f AllowanceFacts) error {
	if !f.Allowance.Open() || f.Allowance.Used >= f.Allowance.Places {
		return errRule
	}
	return nil
}

func under(id string, rule func(AllowanceFacts) error) Under {
	return Under{ID: id, By: "claude-a2p2", Clock: at(t0.Add(time.Minute)), Check: rule}
}

func mayAny(Allowance, time.Time) error { return nil }

func testAllowance(id string) Allowance {
	return Allowance{ID: id, Kind: AllowRoom, Room: logRoom, Places: 1, Net: "on", Listen: "0.0.0.0:7423",
		Created: t0, Expires: t0.Add(time.Hour)}
}

func pendingUnder(t *testing.T, s *Store, id string, n int) string {
	t.Helper()
	ctx := context.Background()
	inv := testInvite(n)
	if err := s.CreateAllowedInvite(ctx, inv, under(id, yes)); err != nil {
		t.Fatal(err)
	}
	k := testKey(fmt.Sprint("joiner ", n))
	q := Request{ID: fmt.Sprint("q_", n), Kind: "add", Action: "admit", Room: logRoom, Node: nodeOf(k), Name: "j", Role: "member", Created: t0}
	terms := Terms{Role: "member"}
	if _, err := s.OpenInvite(ctx, inv.SecretHash, q.Node, k.Public().Bytes(), terms, at(t0), mayAny); err != nil {
		t.Fatal(err)
	}
	if err := s.AcceptInvite(ctx, inv.SecretHash, q.Node, k.Public().Bytes(), terms, q, at(t0)); err != nil {
		t.Fatal(err)
	}
	return q.ID
}

func TestAllowanceTwoJoinsAtOnceForOnePlace(t *testing.T) {
	t.Parallel()
	s, ctx := logStore(t)
	if err := s.AddAllowance(ctx, testAllowance("p")); err != nil {
		t.Fatal(err)
	}
	ids := []string{pendingUnder(t, s, "p", 1), pendingUnder(t, s, "p", 2)}
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			u := under("p", freePlace)
			_, errs[i] = s.ApplyLog(ctx, LogBatch{Room: logRoom, Complete: ids[i], Now: t0, Clock: u.Clock, Under: &u})
		}()
	}
	wg.Wait()
	won := slices.Index(errs, nil)
	if won < 0 || !errors.Is(errs[1-won], errRule) {
		t.Fatalf("errors: %v", errs)
	}
	s = reopen(t, s)
	a, err := s.GetAllowance(ctx, "p")
	if err != nil || a.Used != 1 || a.Why != EndedUsed || len(a.LetIn) != 1 || a.LetIn[0].By != "claude-a2p2" {
		t.Fatalf("permission: %+v %v", a, err)
	}
	if q, _ := s.GetRequest(ctx, ids[won]); q.State != RequestApproved || q.Allowance != "p" || q.AllowedBy != "claude-a2p2" {
		t.Fatalf("approved: %+v", q)
	}
	if q, _ := s.GetRequest(ctx, ids[1-won]); q.State != RequestPending || q.Allowance != "" {
		t.Fatalf("the other: %+v", q)
	}
	u := under("p", freePlace)
	if _, err := s.ApplyLog(ctx, LogBatch{Room: logRoom, Complete: ids[1-won], Clock: u.Clock, Under: &u}); !errors.Is(err, errRule) {
		t.Fatalf("after opening again: %v", err)
	}
}

func TestAllowanceApprovalThatFailsKeepsThePlace(t *testing.T) {
	t.Parallel()
	s, ctx := logStore(t)
	if err := s.AddAllowance(ctx, testAllowance("p")); err != nil {
		t.Fatal(err)
	}
	id := pendingUnder(t, s, "p", 1)
	free := func(what string) {
		t.Helper()
		a, _ := s.GetAllowance(ctx, "p")
		q, _ := s.GetRequest(ctx, id)
		if a.Used != 0 || !a.Open() || q.State != RequestPending || q.Allowance != "" {
			t.Fatalf("%s: %+v %+v", what, a, q)
		}
	}
	s.testHook = func(p string) error {
		if p == "log:access" {
			return errRule
		}
		return nil
	}
	u := under("p", yes)
	_, err := s.ApplyLog(ctx, LogBatch{Room: logRoom, Complete: id, Clock: u.Clock, Under: &u})
	s.testHook = nil
	if !errors.Is(err, errRule) {
		t.Fatal(err)
	}
	free("failed after the count")
	u.Check = no
	if _, err := s.ApplyLog(ctx, LogBatch{Room: logRoom, Complete: id, Clock: u.Clock, Under: &u}); !errors.Is(err, errRule) {
		t.Fatal(err)
	}
	free("refused by the rule")

	u = under("p", yes)
	u.Clock = at(t0.Add(time.Hour))
	if _, err := s.ApplyLog(ctx, LogBatch{Room: logRoom, Complete: id, Clock: u.Clock, Under: &u}); !errors.Is(err, ErrInviteExpired) {
		t.Fatalf("an expired invite: %v", err)
	}
	free("expired")
}

func TestAllowanceActsWriteNothingWhenRefused(t *testing.T) {
	t.Parallel()
	s, ctx := logStore(t)
	join := Allowance{ID: "j", Kind: AllowJoin, Machines: []string{"admin"}, Places: 1, Net: "outbound", Created: t0, Expires: t0.Add(time.Hour)}
	for _, a := range []Allowance{testAllowance("p0"), join, testAllowance("p")} {
		if err := s.AddAllowance(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	for id, why := range map[string]string{"p0": EndedReplaced, "p": "", "j": ""} {
		if a, _ := s.GetAllowance(ctx, id); a.Why != why {
			t.Fatalf("%s ended %q", id, a.Why)
		}
	}
	if err := s.CreateAllowedInvite(ctx, testInvite(1), under("p", no)); !errors.Is(err, errRule) {
		t.Fatal(err)
	}
	if _, err := s.GetInvite(ctx, testInvite(1).SecretHash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a refused invite is stored: %v", err)
	}
	d := Request{ID: "d1", Kind: RequestNetwork, Action: "on", Name: "0.0.0.0:7423", Created: t0, DecidedAt: t0}
	if err := s.RecordAllowedDecision(ctx, d, under("p", no)); !errors.Is(err, errRule) {
		t.Fatal(err)
	}
	if _, ok, _ := s.LatestDecision(ctx, RequestNetwork); ok {
		t.Fatal("a refused decision is stored")
	}
	if _, _, err := s.AddAllowedJoin(ctx, Join{Invite: "i1", Room: logRoom, Admin: "admin", Created: t0}, under("j", no)); !errors.Is(err, errRule) {
		t.Fatal(err)
	}
	if _, err := s.GetJoin(ctx, "i1"); !errors.Is(err, ErrNotFound) {
		t.Fatal("a refused join is stored")
	}

	if err := s.RecordDecision(ctx, d); err != nil {
		t.Fatal(err)
	}
	if err := s.AddAllowance(ctx, testAllowance("p2")); !errors.Is(err, ErrNetChanged) {
		t.Fatalf("over a changed decision: %v", err)
	}
	if a, _ := s.GetAllowance(ctx, "p"); !a.Open() {
		t.Fatal("the refused permission replaced the open one")
	}
}

func TestAllowanceJoinTakesItsPlaceWhenItCompletes(t *testing.T) {
	t.Parallel()
	s, ctx := logStore(t)
	a := Allowance{ID: "j", Kind: AllowJoin, Machines: []string{"admin"}, Places: 1, Created: t0, Expires: t0.Add(time.Hour)}
	if err := s.AddAllowance(ctx, a); err != nil {
		t.Fatal(err)
	}
	joining := func(f AllowanceFacts) error {
		if f.Joining {
			return errRule
		}
		return nil
	}
	for i, end := range []string{JoinRefused, JoinExpired, JoinSigned} {
		if got, err := s.Joins(ctx, JoinAccepted); err != nil || len(got) != 0 {
			t.Fatalf("before allowed join: %v %v", got, err)
		}
		j := Join{Invite: fmt.Sprint("i", i), Room: logRoom, Admin: "admin", Created: t0}
		if _, added, err := s.AddAllowedJoin(ctx, j, under("j", joining)); err != nil || !added {
			t.Fatalf("%s: %v", end, err)
		}
		if got, err := s.Joins(ctx, JoinAccepted); err != nil || len(got) != 1 || got[0].Invite != j.Invite {
			t.Fatalf("after allowed join: %v %v", got, err)
		}
		if _, _, err := s.AddAllowedJoin(ctx, Join{Invite: "other", Room: logRoom, Created: t0}, under("j", joining)); !errors.Is(err, errRule) {
			t.Fatalf("a second join while one is in progress: %v", err)
		}
		if _, added, err := s.AddAllowedJoin(ctx, j, under("j", joining)); err != nil || added {
			t.Fatalf("the same join again: %v %v", added, err)
		}
		if err := s.EndJoin(ctx, j.Invite, end, "", t0); err != nil {
			t.Fatal(err)
		}
		want := 0
		if end == JoinSigned {
			want = 1
		}
		if a, _ := s.GetAllowance(ctx, "j"); a.Used != want || a.Open() != (want == 0) {
			t.Fatalf("after %s: %+v", end, a)
		}
	}
}

func TestPairReplacesOnlyTheSamePeerAndKeepsTenRecentUsesUntilStopped(t *testing.T) {
	t.Parallel()
	s, ctx := logStore(t)
	peer := nodeOf(testKey("peer"))
	pair := Allowance{ID: PairIDPrefix + "first", Kind: AllowPair, Machines: []string{peer}, Created: t0, Expires: time.Unix(0, 0)}
	other := pair
	other.ID, other.Machines = PairIDPrefix+"other", []string{nodeOf(testKey("other"))}
	setup := Allowance{ID: "temporary", Kind: AllowJoin, Machines: pair.Machines, Places: 1, Created: t0, Expires: t0.Add(time.Hour)}
	for _, a := range []Allowance{setup, pair, other} {
		if err := s.AddAllowance(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	first := pair.ID
	pair.ID = PairIDPrefix + "replacement"
	if err := s.AddAllowance(ctx, pair); err != nil {
		t.Fatal(err)
	}
	get := func(id string) Allowance {
		t.Helper()
		a, err := s.GetAllowance(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	if get(first).Why != EndedReplaced || !get(setup.ID).Open() || !get(other.ID).Open() {
		t.Fatal("pair replacement crossed peer or permission boundaries")
	}
	later := t0.Add(24 * time.Hour)
	if ended, err := s.SettleAllowances(ctx, at(later), func(Allowance, time.Time) string { return EndedTime }); err != nil || len(ended) != 1 || ended[0].ID != setup.ID {
		t.Fatalf("settled %+v, %v", ended, err)
	}
	if !get(pair.ID).Seen.Equal(t0) {
		t.Fatal("periodic settlement rewrote a pairing")
	}
	for i := 0; i < 12; i++ {
		j := Join{Invite: fmt.Sprint("i", i), Room: fmt.Sprint("r", i), Admin: peer, Role: "member", History: true, Created: later}
		if _, added, err := s.AddAllowedJoin(ctx, j, under(pair.ID, yes)); err != nil || !added {
			t.Fatalf("add join %d: %v", i, err)
		}
		if err := s.EndJoin(ctx, j.Invite, JoinSigned, "", later); err != nil {
			t.Fatal(err)
		}
	}
	if got := get(pair.ID); !got.Open() || got.Used != 12 || len(got.LetIn) != 10 || got.LetIn[0].Room != "r2" || got.LetIn[9].Room != "r11" {
		t.Fatalf("after 12 uses: %+v", got)
	}
	if stopped, err := s.StopAllowances(ctx, pair.ID, later); err != nil || len(stopped) != 1 || stopped[0].Why != EndedStopped || !get(other.ID).Open() {
		t.Fatalf("stop pair: %+v, %v", stopped, err)
	}
}

func TestPairRejectsAmbiguousIDsAndInvalidTerms(t *testing.T) {
	t.Parallel()
	s, ctx := logStore(t)
	for _, edit := range []func(*Allowance){
		func(a *Allowance) { a.Kind = AllowJoin },
		func(a *Allowance) { a.ID = "p_setup" },
		func(a *Allowance) { a.Machines = nil },
		func(a *Allowance) { a.Machines = []string{"short"} },
		func(a *Allowance) { a.Net = "on" },
		func(a *Allowance) { a.Room = logRoom },
		func(a *Allowance) { a.Places = 1 },
		func(a *Allowance) { a.Expires = t0.Add(time.Hour) },
	} {
		a := Allowance{ID: PairIDPrefix + "peer", Kind: AllowPair, Machines: []string{nodeOf(testKey("peer"))}, Created: t0, Expires: time.Unix(0, 0)}
		edit(&a)
		if err := s.AddAllowance(ctx, a); err == nil {
			t.Fatalf("stored invalid terms: %+v", a)
		}
	}
}

func TestPairDoesNotKeepUnusedSetupNetworkingOn(t *testing.T) {
	t.Parallel()
	s, ctx := logStore(t)
	a := testAllowance("setup")
	if err := s.AddAllowance(ctx, a); err != nil {
		t.Fatal(err)
	}
	on := Request{ID: "on", Kind: RequestNetwork, Action: "on", Created: t0, DecidedAt: t0}
	if err := s.RecordAllowedDecision(ctx, on, under(a.ID, yes)); err != nil {
		t.Fatal(err)
	}
	pair := Allowance{ID: PairIDPrefix + "peer", Kind: AllowPair, Machines: []string{nodeOf(testKey("peer"))}, Created: t0, Expires: time.Unix(0, 0)}
	if err := s.AddAllowance(ctx, pair); err != nil {
		t.Fatal(err)
	}
	later := t0.Add(time.Hour)
	if _, err := s.StopAllowances(ctx, a.ID, later); err != nil {
		t.Fatal(err)
	}
	off := Request{ID: "off", Kind: RequestNetwork, Action: "off", Created: later, DecidedAt: later}
	id, err := s.TakeBackNetwork(ctx, off, at(later), func(x NetworkTaken, _ time.Time) bool { return !x.Needed })
	if err != nil || id != a.ID {
		t.Fatalf("take back: %s %v", id, err)
	}
	off.ID = "manual"
	if err := s.RecordDecision(ctx, off); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetAllowance(ctx, pair.ID); err != nil || !got.Open() {
		t.Fatalf("net off ended pair: %+v %v", got, err)
	}
}
