package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

var storePaths = map[*Store]string{}

func reopen(t *testing.T, s *Store) *Store {
	t.Helper()
	s2, err := Open(storePaths[s])
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s2.Close() })
	return s2
}

func logStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	s, path := openTest(t)
	storePaths[s] = path
	ctx := context.Background()
	if _, err := s.CreateLogRoom(ctx, logRoom, "team", testCreate(t), nil, t0); err != nil {
		t.Fatal(err)
	}
	return s, ctx
}

func testInvite(n int) Invite {
	return Invite{SecretHash: fmt.Sprintf("%064x", n), Secret: fmt.Sprintf("%032x", n+1), Room: logRoom, Role: "member",
		Created: t0, Expires: t0.Add(30 * time.Minute)}
}

func at(when time.Time) func() time.Time { return func() time.Time { return when } }
