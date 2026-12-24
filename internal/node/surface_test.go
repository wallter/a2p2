package node

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"

	"github.com/wallter/a2p2/internal/store"
)

type surfEnv struct {
	t    testing.TB
	path string
	key  *core.PrivateKey
	st   *store.Store
	s    *Surface

	net   Network
	tr    wire.JoinTransport
	addrs []string
	now   func() time.Time
}

func newSurf(t testing.TB) *surfEnv {
	t.Helper()
	seed := make([]byte, 32)
	seed[0] = 7
	e := &surfEnv{t: t, path: fixturePath(t), key: derive(seed)}
	e.open()
	return e
}

func (e *surfEnv) open() {
	e.t.Helper()
	st, err := store.OpenTest(e.path)
	if err != nil {
		e.t.Fatal(err)
	}
	e.st = st
	e.t.Cleanup(func() { st.Close() })
	m := NewMachine(st, e.key, MachineOpts{Now: e.now})
	r, err := OpenRooms(context.Background(), m)
	if err != nil {
		e.t.Fatal(err)
	}
	o := SurfaceOpts{Name: "solo", Book: addrbook.NewBook(), Network: e.net, Addrs: func() []string { return e.addrs }}
	if e.tr != nil {
		o.Joiner = NewJoiner(r, e.tr, JoinerOpts{Name: "solo"})
	}
	e.s, err = OpenSurface(context.Background(), m, r, o)
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *surfEnv) restart() {
	e.t.Helper()
	e.st.Close()
	e.open()
}

func (e *surfEnv) agent(label string) string {
	e.t.Helper()
	a, err := e.s.Register(context.Background(), "test", label, "/work/"+label)
	if err != nil {
		e.t.Fatal(err)
	}
	return a.ID
}

func (e *surfEnv) send(in SendInput) Sent {
	e.t.Helper()
	s, err := e.s.Send(context.Background(), in)
	if err != nil {
		e.t.Fatalf("send %+v: %v", in, err)
	}
	return s
}

// asks writes a room post that asks for handled reports, as versions before
// v0.20.0 did.
func (e *surfEnv) asks(label, text string) Sent {
	e.t.Helper()
	s, err := e.s.m.Send(context.Background(), Draft{Room: e.s.LocalRoom(), Agent: label, Text: text, AskHandled: true})
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

func (e *surfEnv) inbox(agent string) []Entry {
	e.t.Helper()
	v, err := e.s.Inbox(context.Background(), agent, "", InboxOpts{})
	if err != nil {
		e.t.Fatal(err)
	}
	return v.Entries
}

func (e *surfEnv) read(agent string) []Entry {
	e.t.Helper()
	es := e.inbox(agent)
	e.confirmPage(agent, es)
	return es
}

func (e *surfEnv) confirmPage(agent string, es []Entry) {
	e.t.Helper()
	var reads []store.Read
	for _, x := range es {
		reads = append(reads, store.Read{Key: x.Key, Version: x.Version})
	}
	res, err := e.s.Seen(context.Background(), agent, reads)
	if err != nil {
		e.t.Fatal(err)
	}
	if len(res) != len(reads) {
		e.t.Fatalf("got %d confirmation results, want %d", len(res), len(reads))
	}
	for _, r := range res {
		if !r.Confirmed {
			e.t.Fatalf("seen %s refused: %s", r.Key, r.Reason)
		}
	}
}

func isUser(err error) bool {
	_, ok := err.(*UserError)
	return ok
}

func TestSurfaceLocalRoomIsCreatedOnceAndOnlyThisMachineIsInIt(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := context.Background()
	local := e.s.LocalRoom()
	if got, err := e.s.ResolveRoom(ctx, ""); err != nil || got != local {
		t.Fatalf("default room = %q, %v", got, err)
	}
	if got, err := e.s.ResolveRoom(ctx, LocalLabel); err != nil || got != local {
		t.Fatalf("local by label = %q, %v", got, err)
	}
	e.restart()
	if e.s.LocalRoom() != local {
		t.Fatal("local room changed across a restart")
	}
	rooms, err := e.s.RoomList(ctx, "")
	if err != nil || len(rooms) != 1 || rooms[0].ID != local || len(rooms[0].Members) != 1 || rooms[0].Members[0].Node != e.s.m.ID {
		t.Fatalf("rooms = %+v, %v", rooms, err)
	}
	if _, err := e.s.Invite(ctx, "", "", false); !isUser(err) {
		t.Fatalf("invite to local: %v", err)
	}
	if err := e.s.Leave(ctx, ""); !isUser(err) {
		t.Fatalf("leave local: %v", err)
	}
	agents, _ := e.s.Agents(ctx)
	if len(agents) != 1 || agents[0].ID != e.s.HumanID() {
		t.Fatalf("agents = %+v", agents)
	}
}

func TestSurfaceResolvesRoomsByLabelAndRefusesAmbiguousLabels(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := context.Background()
	a, err := e.s.CreateRoom(ctx, "team")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := e.s.ResolveRoom(ctx, "team"); err != nil || got != a.ID {
		t.Fatalf("by label: %q %v", got, err)
	}
	if _, err := e.s.CreateRoom(ctx, "team"); !isUser(err) || !strings.Contains(err.Error(), "already have a room called") {
		t.Fatalf("a second room of one name: %v", err)
	}
	b := e.sameName(t, "team")
	if _, err := e.s.ResolveRoom(ctx, "team"); !isUser(err) || !strings.Contains(err.Error(), a.ID) || !strings.Contains(err.Error(), b.ID) {
		t.Fatalf("ambiguous: %v", err)
	}
	if got, err := e.s.ResolveRoom(ctx, b.ID); err != nil || got != b.ID {
		t.Fatalf("by id: %q %v", got, err)
	}
	if _, err := e.s.ResolveRoom(ctx, "nope"); !isUser(err) {
		t.Fatalf("unknown: %v", err)
	}
	if _, err := e.s.CreateRoom(ctx, "bad label"); !isUser(err) {
		t.Fatalf("bad label: %v", err)
	}
}

func TestSurfaceSendInboxSeenReplyAckThreadHistoryTrace(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := context.Background()
	alice, bob := e.agent("alice"), e.agent("bob")
	q := e.send(SendInput{Agent: alice, Text: "first line\nsecond", To: []string{bob}})
	if es := e.inbox(alice); len(es) != 0 {
		t.Fatalf("own message unread: %+v", es)
	}
	es := e.read(bob)
	if len(es) != 1 || es[0].ID != q.ID || es[0].From != alice || len(es[0].To) != 1 || AgentID(es[0].To[0]) != bob {
		t.Fatalf("bob's inbox = %+v", es)
	}
	if es := e.inbox(bob); len(es) != 0 {
		t.Fatalf("seen did not confirm: %+v", es)
	}

	r := e.send(SendInput{Agent: bob, Text: "answer", ReplyTo: q.ID})
	es = e.read(alice)
	if len(es) != 1 || es[0].ID != r.ID || es[0].Parent != q.ID || es[0].Thread != q.ID || es[0].ParentState != ParentHere {
		t.Fatalf("alice's inbox = %+v", es)
	}
	h, err := e.s.Ack(ctx, bob, q.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Ack(ctx, alice, q.ID, ""); !isUser(err) {
		t.Fatalf("author acks own: %v", err)
	}
	th, err := e.s.Thread(ctx, alice, q.ID, "")
	if err != nil || len(th) != 2 || th[0].ID != q.ID || th[1].ID != r.ID {
		t.Fatalf("thread = %+v, %v", th, err)
	}
	br, err := e.s.Thread(ctx, alice, r.ID, "")
	if err != nil || len(br) != 1 || br[0].ID != r.ID {
		t.Fatalf("branch = %+v, %v", br, err)
	}
	hist, err := e.s.History(ctx, "", "", "", 0)
	if err != nil || len(hist) != 2 || hist[0].ID != q.ID {
		t.Fatalf("history = %+v, %v", hist, err)
	}
	if older, err := e.s.History(ctx, "", "", r.ID, 0); err != nil || len(older) != 1 || older[0].ID != q.ID {
		t.Fatalf("history before = %+v, %v", older, err)
	}
	tr, err := e.s.Trace(ctx, q.ID)
	if err != nil || !tr.Saved || tr.Reason != store.ReasonLive || tr.Room != e.s.LocalRoom() ||
		len(tr.Handled) != 1 || tr.Handled[0].Agent != bob {
		t.Fatalf("trace = %+v, %v (handled %s)", tr, err, h.ID)
	}
	if _, err := e.s.Trace(ctx, strings.Repeat("0", 32)); !isUser(err) {
		t.Fatalf("trace unknown: %v", err)
	}
}

func TestSurfaceReplacesAndWithdraws(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	e.level(bob, "", store.LevelAll)
	m := e.send(SendInput{Agent: alice, Text: "v1"})
	e.read(bob)
	e.send(SendInput{Agent: alice, Replaces: m.ID, Text: "v2"})
	es := e.read(bob)
	if len(es) != 1 || es[0].Kind != EntryReplaced || es[0].Text != "v2" {
		t.Fatalf("replaced = %+v", es)
	}
	e.send(SendInput{Agent: alice, Replaces: m.ID})
	es = e.read(bob)
	if len(es) != 1 || es[0].Kind != EntryWithdrawn {
		t.Fatalf("withdrawn = %+v", es)
	}
	if _, err := e.s.Send(context.Background(), SendInput{Agent: alice, Replaces: m.ID, Text: "x", To: []string{bob}}); !isUser(err) {
		t.Fatalf("replace with to: %v", err)
	}
}

func TestSurfaceRefusesForeignAgentsAndUnknownAddressees(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := context.Background()
	alice := e.agent("alice")
	for _, in := range []SendInput{
		{Agent: "alice@deadbeef", Text: "x"},
		{Agent: alice, Text: " "},
		{Agent: alice, Text: "x", To: []string{"bob@deadbeef"}},
		{Agent: alice, Text: "x", To: []string{Everyone, alice}},
		{Agent: alice, Text: "x", Room: "nowhere"},
	} {
		if _, err := e.s.Send(ctx, in); !isUser(err) {
			t.Errorf("%+v: %v", in, err)
		}
	}
	if _, err := e.s.Register(ctx, "cli", HumanLabel, ""); !isUser(err) {
		t.Fatalf("human label taken by a script: %v", err)
	}
	if _, err := e.s.Inbox(ctx, alice, "", InboxOpts{Wait: 3 * time.Minute}); !isUser(err) {
		t.Fatalf("wait bound: %v", err)
	}
	e.send(SendInput{Agent: alice, Text: "to all", To: []string{Everyone}})
}

func TestSurfaceUnreadCountsAndFirstLinesNeverMarkSeen(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := context.Background()
	alice, bob := e.agent("alice"), e.agent("bob")
	e.level(bob, "", store.LevelAll)
	e.send(SendInput{Agent: alice, Text: "line one\nline two"})
	e.send(SendInput{Agent: alice, Text: strings.Repeat("y", 200)})
	for range 3 {
		u, err := e.s.Unread(ctx, bob, "", true)
		if err != nil || u.Count != 2 || len(u.Rooms) != 1 || u.Rooms[0].Count != 2 ||
			len(u.First) != 2 || u.First[0].Line != "line one" || !strings.HasSuffix(u.First[1].Line, "...") {
			t.Fatalf("unread = %+v, %v", u, err)
		}
	}
	if u, _ := e.s.Unread(ctx, bob, "", false); len(u.First) != 0 {
		t.Fatalf("first lines without asking: %+v", u)
	}
	if es := e.inbox(bob); len(es) != 2 {
		t.Fatalf("unread marked something seen: %+v", es)
	}
}

func TestSurfaceInboxWaitReturnsWhenAMessageArrives(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	e.level(bob, "", store.LevelAll)

	waiting := make(chan struct{}, 1)
	e.s.waiting = func() {
		select {
		case waiting <- struct{}{}:
		default:
		}
	}
	sent := make(chan time.Time, 1)
	go func() {
		<-waiting
		sent <- time.Now()
		e.s.Send(context.Background(), SendInput{Agent: alice, Text: "wake"})
	}()
	v, err := e.s.Inbox(context.Background(), bob, "", InboxOpts{Wait: 20 * time.Second})
	at := <-sent
	if err != nil || len(v.Entries) != 1 {
		t.Fatalf("%+v %v", v, err)
	}
	if d := time.Since(at); d > 700*time.Millisecond {
		t.Fatalf("woke %v after the send: the fallback poll, not the wake", d)
	}
	e.s.waiting = nil
	start := time.Now()
	v, err = e.s.Inbox(context.Background(), alice, "", InboxOpts{Wait: 300 * time.Millisecond})
	if err != nil || len(v.Entries) != 0 || time.Since(start) < 300*time.Millisecond {
		t.Fatalf("empty wait: %+v %v after %v", v, err, time.Since(start))
	}
}

func TestSurfaceSeenConfirmsOnlyWhatTheInboxLastShowed(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := context.Background()
	alice, bob := e.agent("alice"), e.agent("bob")
	e.level(bob, "", store.LevelAll)
	m := e.send(SendInput{Agent: alice, Text: "v1"})
	es := e.inbox(bob)
	e.send(SendInput{Agent: alice, Replaces: m.ID, Text: "v2"})
	e.inbox(bob)
	res, err := e.s.Seen(ctx, bob, []store.Read{{Key: es[0].Key, Version: es[0].Version}, {Key: strings.Repeat("a", 32)}})
	if err != nil || len(res) != 2 || res[0].Confirmed || res[0].Reason != SeenVersionChanged || res[1].Confirmed || res[1].Reason != SeenNotShown {
		t.Fatalf("seen = %+v, %v", res, err)
	}
}

// sameName makes a room whether or not one here has the name, as a machine
// that joins a room of another can end up with.
func (e *surfEnv) sameName(t testing.TB, label string) RoomInfo {
	t.Helper()
	id, err := e.s.r.CreateRoom(context.Background(), label)
	if err != nil {
		t.Fatal(err)
	}
	info, err := e.s.r.Info(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return info
}
