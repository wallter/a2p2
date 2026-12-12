package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// backToSchema23 makes a fresh home look like a home of the version
// before migration 24 (D103) has run: the code columns of room_invites
// and the index over them back, the version set to 23.
var backToSchema23 = []string{
	`ALTER TABLE room_invites ADD COLUMN code TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE room_invites ADD COLUMN code_expires INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE room_invites ADD COLUMN code_used INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE room_invites ADD COLUMN code_addrs TEXT NOT NULL DEFAULT '[]'`,
	`CREATE UNIQUE INDEX room_invites_code ON room_invites (code) WHERE code != ''`,
	`PRAGMA user_version = 23`,
}

// TestAnInviteMadeForACodeIsAnOrdinaryInviteOnceTheCodesAreGone: a home
// of the version before migration 24 (D103), with an invite made for a
// code — one never resolved, one a resolve bound to a key and used — an
// ordinary invite, a record and the budget row. Opening it loses only
// the code: the invites stay, each an ordinary invite is, the record and
// the rooms with it; the code columns, their index and the budget row go.
func TestAnInviteMadeForACodeIsAnOrdinaryInviteOnceTheCodesAreGone(t *testing.T) {
	s, path := openTest(t)
	ctx := context.Background()
	for _, q := range backToSchema23 {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	// A record, an ordinary invite, and two invites made for a code in
	// testRoom: one issued, one bound by a resolve (code used).
	rec := mk(t, testKey("a"), core.RecordFields{Text: "kept"})
	wantOutcome(t, put(t, s, rec, t0), OutcomeStored)
	inv := func(n int) Invite {
		iv := testInvite(n)
		iv.Room = testRoom
		return iv
	}
	if err := s.CreateInvite(ctx, inv(0)); err != nil {
		t.Fatal(err)
	}
	for i, code := range []string{"AAAAAA", "BBBBBB"} {
		iv := inv(i + 1)
		if _, err := s.db.Exec(`INSERT INTO room_invites (secret_hash, room, role, history, created_at, expires_at, state,
			secret, code, code_expires, code_addrs) VALUES (?,?,?,?,?,?,?,?,?,?,?)`, iv.SecretHash, iv.Room, iv.Role,
			iv.History, ms(iv.Created), ms(iv.Expires), InviteIssued, iv.Secret, code, ms(t0.Add(10*time.Minute)), `["b:2"]`); err != nil {
			t.Fatal(err)
		}
	}
	kb := nodeOf(testKey("b"))
	if _, err := s.db.Exec(`UPDATE room_invites SET code_used = 1, bound_key = ?, bound_pub = ? WHERE code = 'BBBBBB'`,
		kb, []byte("pub")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO meta (key, value) VALUES ('short_budget_tat', 1)`); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, s, "bob")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	var v, n int
	if err := s2.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != baselineVersion+len(migrations) {
		t.Fatalf("version %d, want %d", v, baselineVersion+len(migrations))
	}
	// The code is gone: no column of it remains, and the index and the
	// budget row went with it.
	if err := s2.db.QueryRow(`SELECT count(*) FROM pragma_table_info('room_invites')
		WHERE name IN ('code', 'code_expires', 'code_used', 'code_addrs')`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("code columns left: %d %v", n, err)
	}
	if err := s2.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name = 'room_invites_code'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("index left: %d %v", n, err)
	}
	if err := s2.db.QueryRow(`SELECT count(*) FROM meta WHERE key = 'short_budget_tat'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("budget left: %d %v", n, err)
	}
	// The invites stay, each an ordinary one: the issued ones keep their
	// secret and state, so they can still be opened; the one a resolve
	// bound keeps its binding.
	for i, code := range []string{"AAAAAA", "BBBBBB"} {
		iv, err := s2.GetInvite(ctx, inv(i+1).SecretHash)
		if err != nil {
			t.Fatalf("invite %s: %v", code, err)
		}
		if iv.Secret != fmt.Sprintf("%032x", i+2) || iv.State != InviteIssued || iv.Room != testRoom {
			t.Fatalf("invite %s: %+v", code, iv)
		}
		if code == "BBBBBB" && iv.BoundKey != kb {
			t.Fatalf("invite BBBBBB lost its binding: %+v", iv)
		}
	}
	if _, err := s2.GetInvite(ctx, inv(0).SecretHash); err != nil {
		t.Fatalf("ordinary invite: %v", err)
	}
	// The record and the rooms are as they were.
	if got := snapshot(t, s2, "bob"); len(got.Records) != len(before.Records) || got.Records[0] != before.Records[0] {
		t.Fatalf("records changed:\n%+v\nwere:\n%+v", got, before)
	}
}
