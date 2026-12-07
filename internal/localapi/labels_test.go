package localapi

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// Two sessions of one harness in one directory, one with a name: the hook
// of each finds its own agent when it sends its session's name (issue 9);
// with no name it finds the most recently registered, as before.
func TestHookWithSessionNameFindsItsOwnAgentWhenTwoSessionsShareADirectory(t *testing.T) {
	a, _ := newPair(t)
	plain := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Cwd: "/w/shared"}).ID
	a.ahead(time.Second)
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
	// A hook with no name follows the most recently registered session.
	if u := got(""); u.Agent != named {
		t.Fatalf("hook with no name = %+v, want the most recent, %s", u, named)
	}
}

func lastActive(t *testing.T, m *machine, id string) time.Time {
	t.Helper()
	for _, ag := range call[Status](t, m.c, "status", Empty{}).Agents {
		if ag.ID == id {
			return ag.LastActive
		}
	}
	t.Fatal("agent not listed")
	return time.Time{}
}

// waitActive polls until the agent's last-active time is after t: the
// write is made in the background.
func waitActive(t *testing.T, m *machine, id string, after time.Time) time.Time {
	t.Helper()
	for i := 0; i < 200; i++ {
		if v := lastActive(t, m, id); v.After(after) {
			return v
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("last active did not move past %v", after)
	return time.Time{}
}

// A call that names an agent records its last-active time, at most once a
// minute, whether it writes the agent's id with the short or the full
// machine key; a call that names nobody, or a route that does not exist,
// records nothing (D77).
func TestACallNamingAnAgentRecordsLastActiveOncePerMinute(t *testing.T) {
	a, _ := newPair(t)
	id := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "w", Cwd: "/w/w"}).ID
	r0 := lastActive(t, a, id)
	if r0.IsZero() {
		t.Fatal("registration left last active unset")
	}

	a.ahead(2 * time.Minute)
	call[Unread](t, a.c, "unread", UnreadReq{Agent: id})
	first := waitActive(t, a, id, r0)

	a.ahead(10 * time.Second)
	call[Unread](t, a.c, "unread", UnreadReq{Agent: id})
	time.Sleep(100 * time.Millisecond)
	if again := lastActive(t, a, id); !again.Equal(first) {
		t.Fatalf("a second call within a minute rewrote last active: %v then %v", first, again)
	}

	a.ahead(2 * time.Minute)
	full := "w@" + a.id
	call[Unread](t, a.c, "unread", UnreadReq{Agent: full})
	second := waitActive(t, a, id, first)

	a.ahead(2 * time.Minute)
	call[Unread](t, a.c, "unread", UnreadReq{Harness: "test", Cwd: "/w/w"}) // a hook names no agent id
	time.Sleep(100 * time.Millisecond)
	if v := lastActive(t, a, id); !v.Equal(second) {
		t.Fatalf("a hook call moved last active: %v then %v", second, v)
	}
}

// Another connection holds the database's write lock: a call from an agent
// whose last-active time is fresh does not wait for it, and one whose time
// is stale still returns its answer.
func TestActivityTrackingNeverWaitsForTheWriteLockOnAFreshRead(t *testing.T) {
	a, _ := newPair(t)
	id := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "w", Cwd: "/w/w"}).ID
	db, err := sql.Open("sqlite", store.FileURI(a.db)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(context.Background(), `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	locked := true
	defer func() {
		if locked {
			conn.ExecContext(context.Background(), `ROLLBACK`)
		}
	}()

	start := time.Now()
	call[Unread](t, a.c, "unread", UnreadReq{Agent: id})
	if d := time.Since(start); d > 400*time.Millisecond {
		t.Fatalf("a fresh read waited %v for the write lock", d)
	}
	a.ahead(2 * time.Minute)
	start = time.Now()
	call[Unread](t, a.c, "unread", UnreadReq{Agent: id})
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("a stale read waited %v for the write lock", d)
	}
	if _, err := conn.ExecContext(context.Background(), `ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	locked = false
	// The write that could not be made is made by the next call.
	r0 := lastActive(t, a, id)
	time.Sleep(700 * time.Millisecond)
	call[Unread](t, a.c, "unread", UnreadReq{Agent: id})
	waitActive(t, a, id, r0)
}

// A CLI call acting as the same label registers it again each time: two
// registrations inside the window leave last active where it was, a third
// after the window moves it, and register returns what is stored.
func TestTwoRegistrationsInsideTheWindowLeaveLastActiveAndRegisterReturnsTheStoredValue(t *testing.T) {
	a, _ := newPair(t)
	r1 := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "w", Cwd: "/w/w"})
	a.ahead(10 * time.Second)
	r2 := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "w", Cwd: "/w/w"})
	if r1.LastActive.IsZero() || !r2.LastActive.Equal(r1.LastActive) {
		t.Fatalf("registrations inside the window: %v then %v", r1.LastActive, r2.LastActive)
	}
	if v := lastActive(t, a, r1.ID); !v.Equal(r1.LastActive) {
		t.Fatalf("status shows %v, register returned %v", v, r1.LastActive)
	}
	a.ahead(2 * time.Minute)
	r3 := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "w", Cwd: "/w/w"})
	if !r3.LastActive.After(r2.LastActive) {
		t.Fatalf("a registration after the window left %v", r3.LastActive)
	}
}
