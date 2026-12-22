package node

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestFetchGivenAMessageIdSaysFetchTakesTheSha384NotTheMessageId(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	s, err := OpenSurface(ctx, b.m, b.r, SurfaceOpts{Name: "b"})
	if err != nil {
		t.Fatal(err)
	}
	ag, err := s.Register(ctx, "test", "reader", "")
	if err != nil {
		t.Fatal(err)
	}
	agent := s.agentID(ag.Label, b.m.ID)
	msg, _ := a.sendFiles(room, "alice", "for everyone", writeSource(t, "x.txt", "a file"))
	for _, id := range []string{msg, ShortID(msg), strings.ToUpper(msg)} {
		_, err := s.Fetch(ctx, agent, room, id, "", time.Second)
		if err == nil || !strings.Contains(err.Error(), "fetch takes the sha384 on the file's line in inbox, not the message id") {
			t.Fatalf("fetch %s: %v", id, err)
		}
	}
	if _, err := s.Fetch(ctx, agent, room, strings.Repeat("z", 96), "", time.Second); err == nil || !strings.Contains(err.Error(), "sha384 is 96 lowercase hex") {
		t.Fatalf("fetch a non-hex: %v", err)
	}

	if _, err := s.Fetch(ctx, agent, room, strings.Repeat("a", 95), "", time.Second); err == nil || !strings.Contains(err.Error(), "no file shown to reader has a sha384 that starts") {
		t.Fatalf("fetch a cut sha384: %v", err)
	}
	if _, err := s.Fetch(ctx, agent, room, "abc", "", time.Second); err == nil || !strings.Contains(err.Error(), "give at least 8 characters") {
		t.Fatalf("fetch too short: %v", err)
	}
}
