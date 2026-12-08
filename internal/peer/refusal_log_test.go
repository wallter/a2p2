package peer

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// A removed machine or a stranger that pulls is logged at INFO once an
// hour per peer, so a removal can be confirmed from the log; another peer
// has its own line, and the line names no more than the short id.
func TestARefusedNonMemberIsLoggedAtInfoOncePerHourPerPeer(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	defer slog.SetDefault(old)
	now := time.Unix(1000, 0)
	s := newPullServer(context.Background(), nil)
	s.now = func() time.Time { return now }
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	s.noteRefused(a)
	s.noteRefused(a)
	s.noteRefused(b)
	if n := strings.Count(buf.String(), "pull refused"); n != 2 {
		t.Fatalf("%d lines for two peers, want 2:\n%s", n, buf.String())
	}
	now = now.Add(2 * refusalLogEvery)
	s.noteRefused(a)
	if n := strings.Count(buf.String(), "pull refused"); n != 3 {
		t.Fatalf("%d lines after the hour, want 3", n)
	}
	if strings.Contains(buf.String(), a) {
		t.Fatal("the full key was logged")
	}
}

// A full table keeps what is not yet due: a flood of keys neither makes a
// logged peer log again nor fills the log.
func TestAFullRefusalTableKeepsUnexpiredEntriesAndAddsNoNewLines(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	defer slog.SetDefault(old)
	s := newPullServer(context.Background(), nil)
	now := time.Unix(1000, 0)
	s.now = func() time.Time { return now }
	first := fmt.Sprintf("%064x", 0)
	for i := 0; i < maxNoted; i++ {
		s.noteRefused(fmt.Sprintf("%064x", i))
	}
	lines := strings.Count(buf.String(), "pull refused")
	s.noteRefused(fmt.Sprintf("%064x", maxNoted+1)) // new key, table full
	s.noteRefused(first)                            // logged moments ago
	if n := strings.Count(buf.String(), "pull refused"); n != lines {
		t.Fatalf("lines grew from %d to %d on a full table", lines, n)
	}
}
