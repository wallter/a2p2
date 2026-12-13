package store

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// draftDone (files_requests.go) promises: "a withdrawal or the expiry of the
// message must leave no copy" of the text in a decided send's draft.
// DecideSend and sendLive take the text out when they decide a send. The
// sweep that expires a send nobody confirmed decides it too, so it must
// leave no copy either.
func TestAnExpiredSendLeavesNoCopyOfItsText(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	id := "q_" + strings.Repeat("a", 32)
	src := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(src, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := s.StageFile(id, 0, src, core.MaxFileSize)
	if err != nil {
		t.Fatal(err)
	}
	f := StagedFile{N: 0, SHA384: st.SHA384, Size: st.Size}
	d := SendDraft{Agent: "alice", Text: "the secret message",
		Files: []DraftFile{{StagedFile: f, Name: "f.txt"}}}
	draft, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	q := Request{ID: id, Kind: RequestSendFiles, Room: testRoom, Created: t0, State: RequestPending, Draft: string(draft)}
	if err := s.CreateSendRequest(ctx, q, []StagedFile{f}, 0); err != nil {
		t.Fatal(err)
	}
	if got := draftText(t, s, id); got != "the secret message" {
		t.Fatalf("text while the send waits: %q", got)
	}

	// Nobody confirms it: once StagingLife is over the sweep decides it.
	if _, err := s.SweepFiles(ctx, testRoom, nodeOf(fileKey), t0.Add(core.StagingLife+time.Hour)); err != nil {
		t.Fatal(err)
	}
	if q, err := s.GetRequest(ctx, id); err != nil {
		t.Fatal(err)
	} else if q.State != RequestDeclined || q.Reason != ReasonSendExpired {
		t.Fatalf("after the sweep: state %q reason %q", q.State, q.Reason)
	}
	// The send is decided, so its text must be gone: no copy left behind.
	if got := draftText(t, s, id); got != "" {
		t.Fatalf("the expired send's draft still holds the text %q", got)
	}
}

func draftText(t *testing.T, s *Store, id string) string {
	t.Helper()
	q, err := s.GetRequest(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var d SendDraft
	if err := json.Unmarshal([]byte(q.Draft), &d); err != nil {
		t.Fatal(err)
	}
	return d.Text
}
