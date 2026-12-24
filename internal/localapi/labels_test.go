package localapi

import (
	"context"
	"database/sql"
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func TestHookWithSessionNameFindsItsOwnAgentWhenTwoSessionsShareADirectory(t *testing.T) {
	t.Parallel()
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

	if u := got(""); u.Agent != "" || u.Count != 0 || u.UsesA2P2 || !slices.Equal(u.Several, []AgentCount{{plain, 1}}) {
		t.Fatalf("hook with no name = %+v, want nobody's mailbox and the count of %s", u, plain)
	}
	room, err := a.s.CreateRoom(t.Context(), "elsewhere")
	if err != nil {
		t.Fatal(err)
	}
	inRoom := UnreadReq{Harness: "test", Cwd: "/w/shared", Room: room.ID}
	if u := call[Unread](t, a.c, "unread", inRoom); u.Agent != "" || len(u.Several) != 0 {
		t.Fatalf("mail of another room counted: %+v", u)
	}
	inRoom.Room = "no-such-room"
	if err := a.c.Call(t.Context(), "unread", inRoom, nil); err == nil {
		t.Fatal("an unknown room was accepted")
	}
	if u := got("test-shared"); u.Count != 1 {
		t.Fatalf("the look at both marked mail seen: %+v", u)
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

func TestACallNamingAnAgentRecordsLastActiveOncePerMinute(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	id := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "w", Cwd: "/w/w"}).ID
	r0 := lastActive(t, a, id)
	if !r0.IsZero() {
		t.Fatalf("a registration counts as activity: %v", r0)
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
	call[Unread](t, a.c, "unread", UnreadReq{Harness: "test", Cwd: "/w/w"})
	time.Sleep(100 * time.Millisecond)
	if v := lastActive(t, a, id); !v.Equal(second) {
		t.Fatalf("a hook call moved last active: %v then %v", second, v)
	}
}

func TestIdentityByLabelLeavesLastActiveAlone(t *testing.T) {
	t.Parallel()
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

func TestActivityTrackingNeverWaitsForTheWriteLockOnAFreshRead(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	id := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "w", Cwd: "/w/w"}).ID
	call[Unread](t, a.c, "unread", UnreadReq{Agent: id})
	waitActive(t, a, id, time.Time{})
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

func TestRegistrationsAndTheWakeHooksCallsAreNoActivityOfTheAgent(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	register := func(label string) store.Agent {
		return call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: label, Cwd: "/w/" + label})
	}
	w, writer := register("w").ID, register("writer").ID
	call[Unread](t, a.c, "unread", UnreadReq{Agent: w})
	used := waitActive(t, a, w, time.Time{})
	uses := func() bool { return call[Unread](t, a.c, "unread", UnreadReq{Harness: "test", Cwd: "/w/w"}).UsesA2P2 }
	for range 3 {
		a.ahead(node.IdleAfter / 4)
		if got := register("w"); !got.LastActive.Equal(used) {
			t.Fatalf("a registration returned %v, want %v", got.LastActive, used)
		}
		call[SendResp](t, a.c, "send", SendReq{Agent: writer, Text: "for w", To: []string{w}})
		q := InboxReq{Agent: w, WaitMark: true, SignalOnly: true, Wake: true, WaitMS: 1000}
		if m := call[MarkResp](t, a.c, "inbox_wake", q); m.Unread == 0 {
			t.Fatal("no mail to report")
		} else {
			call[MarkCommitResp](t, a.c, "inbox_mark_commit", MarkCommitReq{Agent: w, Mark: m.Mark})
		}
		if !uses() {
			t.Fatal("used less than IdleAfter ago")
		}
	}
	time.Sleep(50 * time.Millisecond) // a mark is written in the background
	if v := lastActive(t, a, w); !v.Equal(used) {
		t.Fatalf("last active moved from %v to %v", used, v)
	}
	a.ahead(node.IdleAfter / 4)
	if uses() {
		t.Fatal("the hook's calls and registrations renewed it")
	}
}

func TestASendSaysWhenThisMachineIsTheOnlyMemberOfTheRoom(t *testing.T) {
	t.Parallel()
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

// A watcher may run for days with no agent behind it.
func TestAWatchersCallsAreNoActivityOfTheAgent(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	register := func(label string) string {
		return call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: label, Cwd: "/w/" + label}).ID
	}
	w, writer := register("w"), register("writer")
	call[Unread](t, a.c, "unread", UnreadReq{Agent: w})
	used := waitActive(t, a, w, time.Time{})
	listen := func(kind string) *ListenReq { return &ListenReq{Kind: kind, Since: time.Now(), Again: true} }
	watchers := map[string]InboxReq{
		"--watch":              {Listen: listen(node.ListenWatch)},
		"--watch, an adapter":  {Listen: listen(node.ListenWatch), SignalOnly: true},
		"one wait, an adapter": {Listen: listen(node.ListenWait), SignalOnly: true},
	}
	for name, q := range watchers {
		a.ahead(2 * store.ActiveEvery)
		call[SendResp](t, a.c, "send", SendReq{Agent: writer, Text: "for w", To: []string{w}})
		q.Agent, q.WaitMark, q.WaitMS = w, true, 1000
		m := call[MarkResp](t, a.c, "inbox_mark", q)
		if m.Unread == 0 {
			t.Fatal(name, "no mail to report")
		}
		call[InboxResp](t, a.c, "inbox_wait", InboxReq{Agent: w, Snapshot: true}) // as --settle does
		call[MarkCommitResp](t, a.c, "inbox_mark_commit", MarkCommitReq{Agent: w, Mark: m.Mark})
	}
	time.Sleep(50 * time.Millisecond) // a mark is written in the background
	if v := lastActive(t, a, w); !v.Equal(used) {
		t.Fatalf("last active moved from %v to %v", used, v)
	}
	a.ahead(2 * store.ActiveEvery)
	call[MarkResp](t, a.c, "inbox_mark", InboxReq{Agent: w, WaitMark: true, WaitMS: 1, Listen: listen(node.ListenWait)})
	waitActive(t, a, w, used) // the agent's own wait counts
}
