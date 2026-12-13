package node

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Requirements: L1, D109. A fetch given a message id, in full or as the
// short form inbox shows it, says what fetch takes: the sha384 on the
// file's line in inbox, not the message id. Other arguments that are no
// sha384 keep saying what a sha384 is.
func TestFetchGivenAMessageIdSaysFetchTakesTheSha384NotTheMessageId(t *testing.T) {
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
	// a sha384 cut short is longer than any message id: no id hint
	if _, err := s.Fetch(ctx, agent, room, strings.Repeat("a", 95), "", time.Second); err == nil || !strings.Contains(err.Error(), "sha384 is 96 lowercase hex") {
		t.Fatalf("fetch a cut sha384: %v", err)
	}
	if _, err := s.Fetch(ctx, agent, room, "abc", "", time.Second); err == nil || !strings.Contains(err.Error(), "sha384 is 96 lowercase hex") {
		t.Fatalf("fetch too short: %v", err)
	}
}
