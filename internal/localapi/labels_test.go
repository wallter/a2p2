package localapi

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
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

// Looking up a label must not count as activity by its owner (D125).
func TestIdentityByLabelLeavesLastActiveAlone(t *testing.T) {
	a, _ := newPair(t)
	id := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "reader"}).ID
	before := lastActive(t, a, id)
	a.ahead(2 * time.Minute)
	req := IdentityReq{Label: "reader"}
	if got := call[node.AgentIdentity](t, a.c, "identity", req); got.Agent != id || agentOf(req) != "" {
		t.Fatalf("unexpected identity: %+v", got)
	}
	if after := lastActive(t, a, id); !after.Equal(before) {
		t.Fatalf("active time moved from %v to %v", before, after)
	}
	userError(t, a.c, "identity", IdentityReq{Label: "reader!"})
	userError(t, a.c, "identity", IdentityReq{Label: "reader", Agent: id})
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
	// The stale read's own background write may or may not have landed by
	// now: it can take the lock the moment it is released. So the check
	// moves the clock past the window again and asks for a time no earlier
	// write can have: a later call makes the write that could not be made.
	// A call that finds a write still in flight is skipped, so it asks again.
	a.ahead(2 * time.Minute)
	floor := time.Now().Add(time.Duration(a.skew.Load())).Add(-time.Minute)
	for i := 0; ; i++ {
		call[Unread](t, a.c, "unread", UnreadReq{Agent: id})
		if lastActive(t, a, id).After(floor) {
			break
		}
		if i == 200 {
			t.Fatalf("last active did not move past %v", floor)
		}
		time.Sleep(10 * time.Millisecond)
	}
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

// A send says whether this machine is the room's only member, so the
// agent's note does not claim that other machines fetch the message:
// true in the local room and in a new room, false once a second machine
// has been admitted.
func TestASendSaysWhenThisMachineIsTheOnlyMemberOfTheRoom(t *testing.T) {
	a, b := newPair(t)
	alice := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "alice", Cwd: "/w/alice"}).ID
	if r := call[SendResp](t, a.c, "send", SendReq{Agent: alice, Text: "local"}); !r.OnlyMachine {
		t.Fatalf("local room send: %+v", r)
	}
	room := call[Room](t, a.c, "room/create", RoomReq{Room: "team"})
	if r := call[SendResp](t, a.c, "send", SendReq{Agent: alice, Room: "team", Text: "alone"}); !r.OnlyMachine {
		t.Fatalf("new room send: %+v", r)
	}
	inv := call[InviteResp](t, a.c, "room/invite", InviteReq{Room: room.ID, Role: node.RoleMember})
	pv := call[PreviewResp](t, b.c, "room/join", JoinReq{Token: inv.Token})
	call[AcceptResp](t, b.c, "room/join/accept", AcceptReq{Token: inv.Token, Preview: pv.Preview})
	q := call[RequestsResp](t, a.c, "requests", Empty{}).Requests[0]
	call[ConfirmResp](t, a.c, "confirm", ConfirmReq{ID: q.ID, Approve: true, Text: q.Text})
	if r := call[SendResp](t, a.c, "send", SendReq{Agent: alice, Room: "team", Text: "together"}); r.OnlyMachine {
		t.Fatalf("send with a second member: %+v", r)
	}
}
