package localapi

import (
	"context"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// Two sessions of one harness in one directory, one with a name: the hook
// of each finds its own agent when it sends its session's name (issue 9),
// and with no name it still finds the most recently seen, as before.
func TestHookWithSessionNameFindsItsOwnAgentWhenTwoSessionsShareADirectory(t *testing.T) {
	a, _ := newPair(t)
	plain := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Cwd: "/w/shared"}).ID
	named := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "worker2", Cwd: "/w/shared"}).ID
	sender := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "other", Label: "boss", Cwd: "/w/boss"}).ID
	call[SendResp](t, a.c, "send", SendReq{Agent: sender, Text: "for plain", To: []string{plain}})

	got := func(label string) Unread {
		return call[Unread](t, a.c, "unread", UnreadReq{Harness: "test", Label: label, Cwd: "/w/shared"})
	}
	if u := got("worker2"); u.Agent != named || u.Count != 0 {
		t.Fatalf("named session's hook = %+v, want its own agent %s with nothing unread", u, named)
	}
	if u := got("test-shared"); u.Agent != plain || u.Count != 1 {
		t.Fatalf("default-label session's hook = %+v, want %s with 1 unread", u, plain)
	}
	if u := got("nobody"); u.Agent != "" {
		t.Fatalf("a label no agent has must match nobody, got %+v", u)
	}
}

// A call that names an agent records its last-active time, at most once a
// minute, and status lists it (D77).
func TestACallNamingAnAgentRecordsLastActiveOncePerMinute(t *testing.T) {
	a, _ := newPair(t)
	ctx := context.Background()
	id := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "w", Cwd: "/w/w"}).ID
	old := time.Now().Add(-time.Hour)
	if err := a.st.TouchAgent(ctx, store.Agent{ID: id, Label: "w", Harness: "test", Cwd: "/w/w"}, old); err != nil {
		t.Fatal(err)
	}
	active := func() time.Time {
		for _, ag := range call[Status](t, a.c, "status", Empty{}).Agents {
			if ag.ID == id {
				return ag.LastActive
			}
		}
		t.Fatal("agent not listed")
		return time.Time{}
	}
	if got := active(); got.After(old.Add(time.Second)) {
		t.Fatalf("last active %v before any call, want %v", got, old)
	}
	call[Unread](t, a.c, "unread", UnreadReq{Agent: id})
	first := active()
	if time.Since(first) > time.Minute {
		t.Fatalf("last active %v after a call that names the agent", first)
	}
	time.Sleep(5 * time.Millisecond)
	call[Unread](t, a.c, "unread", UnreadReq{Agent: id})
	if again := active(); !again.Equal(first) {
		t.Fatalf("a second call within a minute rewrote last active: %v then %v", first, again)
	}
}

func TestMarkActiveWritesOnlyWhenOlderThanTheInterval(t *testing.T) {
	st, err := store.Open(t.TempDir() + "/a2p2.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	t0 := time.Now().Truncate(time.Millisecond)
	if err := st.TouchAgent(ctx, store.Agent{ID: "x", Label: "x"}, t0); err != nil {
		t.Fatal(err)
	}
	read := func() time.Time { as, _ := st.Agents(ctx); return as[0].LastActive }
	st.MarkActive(ctx, "x", t0.Add(30*time.Second), time.Minute)
	if !read().Equal(t0) {
		t.Fatalf("written within the interval: %v", read())
	}
	st.MarkActive(ctx, "x", t0.Add(2*time.Minute), time.Minute)
	if !read().Equal(t0.Add(2 * time.Minute)) {
		t.Fatalf("not written after the interval: %v", read())
	}
	st.MarkActive(ctx, "nobody", t0.Add(5*time.Minute), time.Minute) // no row, no error
}
