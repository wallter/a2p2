package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// home29 is a home as v0.22 left it.
func home29(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a2p2.db")
	withDB(t, path, func(db *sql.DB) {
		if _, err := db.Exec("PRAGMA application_id = " + strconv.Itoa(appID) + ";" + baseline + positionsStep + `
			INSERT INTO agents (id, label, harness, cwd, first_seen_at, last_seen_at) VALUES ('a@1', 'a', 'claude', '/w', 1, 2);
			INSERT INTO allowances (id, kind, room, machines, places, net, listen, net_base, created, expires, seen)
			  VALUES ('p_1', 'join', '', '["x"]', 1, '', '', '', 1, 2, 1);
			PRAGMA user_version = 29`); err != nil {
			t.Fatal(err)
		}
	})
	return path
}

func TestTheStepsFrom29AddTheirTablesAndKeepTheRows(t *testing.T) {
	t.Parallel()
	path := home29(t)
	const rows = `SELECT id, label, cwd FROM agents UNION ALL SELECT id, kind, machines FROM allowances`
	var before []string
	withDB(t, path, func(db *sql.DB) { before = rowsOf(t, db, rows) })
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	fresh, _ := openTest(t)
	if got, want := schemaOf(t, s.db), schemaOf(t, fresh.db); got != want {
		t.Errorf("schemas differ:\n%s\nwant:\n%s", got, want)
	}
	if got := rowsOf(t, s.db, rows); !slices.Equal(got, before) || len(got) != 2 {
		t.Errorf("rows %v, before %v", got, before)
	}
	if r, err := InspectSchema(path); err != nil || r.Version != latestVersion() {
		t.Errorf("%+v %v", r, err)
	}
	if gs, err := s.Grants(t.Context()); err != nil || len(gs) != 0 {
		t.Errorf("an upgrade gave %v %v", gs, err)
	}
}

// shareWith makes who a member of a room held here.
func shareWith(t *testing.T, s *Store, who string) {
	t.Helper()
	s.BindLocalNode("self")
	if err := s.ReplaceMembers(t.Context(), testRoom, []RoomMember{
		{Node: "self", Member: true, Admitted: true},
		{Node: who, Member: true, Admitted: true},
	}, t0); err != nil {
		t.Fatal(err)
	}
}

func TestAComputerHasOneOpenGrantAndAStoppedOneIsKept(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := context.Background()
	shareWith(t, s, "x")
	for _, id := range []string{"g_1", "g_2"} {
		if err := s.AddGrant(ctx, Grant{ID: id, Kind: GrantComputer, Who: "x", May: "see", Origin: GrantByTerminal, Created: t0, Until: t0.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	if ended, err := s.StopGrants(ctx, "g_1", t0); err != nil || len(ended) != 0 {
		t.Fatalf("a replaced one was stopped again: %v %v", ended, err)
	}
	if ended, err := s.StopGrants(ctx, "", t0); err != nil || len(ended) != 1 || ended[0].ID != "g_2" || ended[0].Rev != 2 {
		t.Fatalf("%+v %v", ended, err)
	}
	gs, err := s.Grants(ctx)
	if err != nil || len(gs) != 2 || gs[0].Why != EndedStopped || gs[1].Why != EndedReplaced {
		t.Fatalf("%+v %v", gs, err)
	}
	if err := s.DismissGrant(ctx, "g_9", 1); err != ErrNotFound {
		t.Fatalf("an unknown one dismissed: %v", err)
	}
}

func TestSettlingLooksOnceAndWritesOnlyWhatIsDue(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	shareWith(t, s, "x")
	if err := s.AddGrant(t.Context(), Grant{ID: "g_1", Kind: GrantComputer, Who: "x", May: "see", Origin: GrantByTerminal, Created: t0, Until: t0.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		why   string
		ended int
	}{{"", 0}, {EndedTime, 1}} {
		looks, before := 0, s.Changes()
		ended, err := s.SettleGrants(t.Context(), t0, func(Grant) string { looks++; return c.why })
		if err != nil || len(ended) != c.ended || looks != 1 || s.Changes() != before+int64(c.ended) {
			t.Errorf("%q: ended %v %v, %d looks, %d changes", c.why, ended, err, looks, s.Changes()-before)
		}
	}
}

func TestOnlyAnEndThatThePersonDidNotBringAboutIsNews(t *testing.T) {
	t.Parallel()
	for why, news := range map[string]bool{
		EndedTime: true, EndedUsed: true, EndedClock: true, EndedNoSharedRoom: true, EndedUnused: true,
		EndedStopped: false, EndedReplaced: false, EndedNetOff: false, EndedRemoval: false, EndedLeft: false,
		EndedNotInConfig: false, EndedSignedOut: false,
	} {
		s, _ := openTest(t)
		ctx := t.Context()
		shareWith(t, s, "x")
		if err := s.AddGrant(ctx, Grant{ID: "g_1", Kind: GrantComputer, Who: "x", May: "see", Origin: GrantByTerminal, Created: t0, Until: t0.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		if gs, err := s.SettleGrants(ctx, t0, func(Grant) string { return why }); err != nil || len(gs) != 1 || gs[0].Shown() != news {
			t.Errorf("grant, %s: %+v %v, want news %v", why, gs, err, news)
		}
		if gs, err := s.Grants(ctx); err != nil || gs[0].Shown() != news {
			t.Errorf("grant stored, %s: %+v %v, want news %v", why, gs, err, news)
		}
		for _, unseen := range []bool{false, true} {
			a := testAllowance(map[bool]string{false: "p_1", true: "p_2"}[unseen])
			a.Kind, a.Room = AllowJoin, ""
			if err := s.AddAllowance(ctx, a); err != nil {
				t.Fatal(err)
			}
			if unseen { // an agent used it, and the person has not read that
				if _, err := s.db.Exec(`UPDATE allowances SET rev = rev + 1 WHERE id = ?`, a.ID); err != nil {
					t.Fatal(err)
				}
			}
			as, err := s.SettleAllowances(ctx, at(t0), func(Allowance, time.Time) string { return why })
			if want := news || unseen && why != EndedStopped; err != nil || len(as) != 1 || as[0].Shown() != want {
				t.Errorf("setup permission, %s, unseen use %v: %+v %v, want news %v", why, unseen, as, err, want)
			}
		}
	}
}

func TestTheRemoteLogIsBounded(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := context.Background()
	shareWith(t, s, "x")
	if err := s.AddGrant(ctx, Grant{ID: "g_1", Kind: GrantComputer, Who: "x", May: "see", Origin: GrantByTerminal, Created: t0, Until: t0.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO remote_log SELECT i, 'x', 'send', '', 'ok' FROM n`, remoteLogKeep); err != nil {
		t.Fatal(err)
	}
	for _, used := range []bool{true, false} {
		if err := s.NoteRemote(ctx, RemoteLine{At: t0, Who: "x", Op: strings.Repeat("y", 3), Result: "ok"}, used); err != nil {
			t.Fatal(err)
		}
	}
	ls, err := s.RemoteLog(ctx)
	if err != nil || len(ls) != remoteLogKeep || ls[0].Op != "yyy" || ls[len(ls)-1].At.UnixMilli() != 3 {
		t.Fatalf("%d lines, the newest %+v, %v", len(ls), ls[0], err)
	}
	if gs, err := s.Grants(ctx); err != nil || !gs[0].Used.Equal(t0) {
		t.Fatalf("the last use: %+v %v", gs, err)
	}
}

func TestLosingOurMembershipAndEndingTheGrantCommitTogether(t *testing.T) {
	var log bytes.Buffer
	old := slog.Default()
	t.Cleanup(func() { slog.SetDefault(old) })
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	s, _ := openTest(t)
	ctx := t.Context()
	shareWith(t, s, "x")
	g := Grant{ID: "g_1", Kind: GrantComputer, Who: "x", May: "see", Origin: GrantByTerminal, Created: t0, Until: t0.Add(time.Hour)}
	if err := s.AddGrant(ctx, g); err != nil {
		t.Fatal(err)
	}
	b := LogBatch{Room: testRoom, MembersGone: []string{"self"}, Now: t0.Add(time.Minute)}
	fail := errors.New("roll back membership")
	s.testHook = func(point string) error {
		if point == "log:access" {
			return fail
		}
		return nil
	}
	_, err := s.ApplyLog(ctx, b)
	s.testHook = nil
	if !errors.Is(err, fail) {
		t.Fatalf("wanted injected failure, got %v", err)
	}
	if ms, err := s.RoomMembers(ctx, testRoom); err != nil || len(ms) != 2 {
		t.Fatalf("after rollback: %v, %v", ms, err)
	}
	if gs, err := s.Grants(ctx); err != nil || len(gs) != 1 || !gs[0].Open() {
		t.Fatalf("after rollback: %v, %v", gs, err)
	}
	if strings.Contains(log.String(), "g_1") {
		t.Fatal("logged a grant end that rolled back")
	}
	if _, err := s.ApplyLog(ctx, b); err != nil {
		t.Fatal(err)
	}
	if gs, err := s.Grants(ctx); err != nil || len(gs) != 1 || gs[0].Why != EndedNoSharedRoom || !gs[0].Ended.Equal(b.Now) {
		t.Fatalf("after commit: %v, %v", gs, err)
	}
	if _, err := s.ApplyLog(ctx, b); err != nil {
		t.Fatal(err)
	}
	if strings.Count(log.String(), "id=g_1") != 1 || !strings.Contains(log.String(), EndedNoSharedRoom) {
		t.Fatalf("expected one log line about the lost grant, got %q", log.String())
	}
	g.ID = "g_2"
	if err := s.AddGrant(ctx, g); err == nil {
		t.Fatal("granted with only the other computer still a member")
	}
}

func TestMembershipCannotRevokeAnOpenGrantWithoutLocalIdentity(t *testing.T) {
	t.Parallel()
	s, path := openTest(t)
	shareWith(t, s, "peer")
	g := Grant{ID: "g_test", Kind: GrantComputer, Who: "peer", May: "see", Origin: GrantByTerminal, Created: t0, Until: t0.Add(time.Hour)}
	if err := s.AddGrant(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	s.Close()
	unbound, err := OpenTest(path)
	if err != nil {
		t.Fatal(err)
	}
	defer unbound.Close()
	if err := unbound.ReplaceMembers(t.Context(), testRoom, nil, t0.Add(time.Minute)); err == nil {
		t.Fatal("applied a membership change without knowing the local computer")
	}
	if grants, err := unbound.OpenGrants(t.Context()); err != nil || len(grants) != 1 || grants[0].ID != g.ID {
		t.Fatalf("open grants: %v, %v", grants, err)
	}
	if members, err := unbound.RoomMembers(t.Context(), testRoom); err != nil || len(members) != 2 {
		t.Fatalf("members: %v, %v", members, err)
	}
}
