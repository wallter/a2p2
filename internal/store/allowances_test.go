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

// backToSchema20 takes migration 21 away again, as a home of the version
// before it has it. The code columns of room_invites come back with it:
// a home of that version has them, and migration 24 drops them again.
var backToSchema20 = []string{`DROP TABLE allowances`, `DROP INDEX room_invites_allowance`, `DROP INDEX joins_allowance`,
	`ALTER TABLE room_invites DROP COLUMN allowance`, `ALTER TABLE room_invites DROP COLUMN allowed_by`,
	`ALTER TABLE requests DROP COLUMN allowance`, `ALTER TABLE requests DROP COLUMN allowed_by`,
	`ALTER TABLE joins DROP COLUMN allowance`, `ALTER TABLE room_files DROP COLUMN ask`,
	`ALTER TABLE room_invites ADD COLUMN code TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE room_invites ADD COLUMN code_expires INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE room_invites ADD COLUMN code_used INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE room_invites ADD COLUMN code_addrs TEXT NOT NULL DEFAULT '[]'`,
	`CREATE UNIQUE INDEX room_invites_code ON room_invites (code) WHERE code != ''`, `PRAGMA user_version = 20`}

var errRule = errors.New("the rule says no")

// yes and no are rules; what a rule says is internal/node's to test.
func yes(AllowanceFacts) error { return nil }
func no(AllowanceFacts) error  { return errRule }

// freePlace is the part of the rule the count depends on.
func freePlace(f AllowanceFacts) error {
	if !f.Allowance.Open() || f.Allowance.Used >= f.Allowance.Places {
		return errRule
	}
	return nil
}

func under(id string, rule func(AllowanceFacts) error) Under {
	return Under{ID: id, By: "claude-a2p2", Clock: at(t0.Add(time.Minute)), Check: rule}
}

// mayAny lets any machine open an invite.
func mayAny(Allowance, time.Time) error { return nil }

func testAllowance(id string) Allowance {
	return Allowance{ID: id, Kind: AllowRoom, Room: logRoom, Places: 1, Net: "on", Listen: "0.0.0.0:7423",
		Created: t0, Expires: t0.Add(time.Hour)}
}

// pendingUnder is an invite made under permission id and accepted, with
// its request waiting.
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
	if _, err := s.OpenInvite(ctx, inv.SecretHash, q.Node, k.Public().Bytes(), "j", nil, terms, at(t0), mayAny); err != nil {
		t.Fatal(err)
	}
	if err := s.AcceptInvite(ctx, inv.SecretHash, q.Node, k.Public().Bytes(), "j", nil, terms, q, at(t0)); err != nil {
		t.Fatal(err)
	}
	return q.ID
}

// Two joins at the same moment for one place: one is approved, the other
// still waits, and the count says one, also after the file is opened
// again.
func TestAllowanceTwoJoinsAtOnceForOnePlace(t *testing.T) {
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

// The check, the count and the approval are one transaction: a failure
// after them, or a rule that says no, leaves none of them behind.
func TestAllowanceApprovalThatFailsKeepsThePlace(t *testing.T) {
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
	testHook = func(p string) error {
		if p == "log:access" {
			return errRule
		}
		return nil
	}
	u := under("p", yes)
	_, err := s.ApplyLog(ctx, LogBatch{Room: logRoom, Complete: id, Clock: u.Clock, Under: &u})
	testHook = nil
	if !errors.Is(err, errRule) {
		t.Fatal(err)
	}
	free("failed after the count")
	u.Check = no
	if _, err := s.ApplyLog(ctx, LogBatch{Room: logRoom, Complete: id, Clock: u.Clock, Under: &u}); !errors.Is(err, errRule) {
		t.Fatal(err)
	}
	free("refused by the rule")
	// The invite's own end stands for a permission as for a person.
	u = under("p", yes)
	u.Clock = at(t0.Add(time.Hour))
	if _, err := s.ApplyLog(ctx, LogBatch{Room: logRoom, Complete: id, Clock: u.Clock, Under: &u}); !errors.Is(err, ErrInviteExpired) {
		t.Fatalf("an expired invite: %v", err)
	}
	free("expired")
}

// Every other act is refused by its rule without a trace, and a second
// permission for the room ends the first and no other.
func TestAllowanceActsWriteNothingWhenRefused(t *testing.T) {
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
	// Given while networking was decided otherwise: not what was shown.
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

// A join takes its place when the admin machine let this one in, not when
// it was accepted: one that is refused or expires leaves it free.
func TestAllowanceJoinTakesItsPlaceWhenItCompletes(t *testing.T) {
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
		j := Join{Invite: fmt.Sprint("i", i), Room: logRoom, Admin: "admin", Created: t0}
		if _, added, err := s.AddAllowedJoin(ctx, j, under("j", joining)); err != nil || !added {
			t.Fatalf("%s: %v", end, err)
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

// A home of the version before opens, keeps its invites, decisions and
// joins, and none of them counts as made under a permission.
func TestAllowanceMigrationKeepsAHomeOfTheVersionBefore(t *testing.T) {
	s, ctx := logStore(t)
	if err := s.CreateInvite(ctx, testInvite(1)); err != nil {
		t.Fatal(err)
	}
	d := Request{ID: "d1", Kind: RequestNetwork, Action: "on", Name: "0.0.0.0:7423", Created: t0, DecidedAt: t0}
	if err := s.RecordDecision(ctx, d); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddJoin(ctx, Join{Invite: "i1", Room: logRoom, Admin: "admin", Created: t0}); err != nil {
		t.Fatal(err)
	}
	for _, q := range backToSchema20 {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	path := storePaths[s]
	s.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	inv, err := s.GetInvite(ctx, testInvite(1).SecretHash)
	if err != nil || inv.Allowance != "" || inv.Role != "member" {
		t.Fatalf("invite: %+v %v", inv, err)
	}
	if q, ok, err := s.LatestDecision(ctx, RequestNetwork); err != nil || !ok || q.ID != "d1" || q.Allowance != "" {
		t.Fatalf("decision: %+v %v", q, err)
	}
	if j, err := s.GetJoin(ctx, "i1"); err != nil || j.Allowance != "" {
		t.Fatalf("join: %+v %v", j, err)
	}
	if as, err := s.Allowances(ctx); err != nil || len(as) != 0 {
		t.Fatalf("permissions: %+v %v", as, err)
	}
}
