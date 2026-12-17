package localapi

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// joinNet carries a join request straight to the admin machine's join
// server, as the TLS transport would: the server's key is checked first and
// the joiner's node id is the server's to learn.
type joinNet struct {
	from   string
	key    *core.PublicKey // what the TLS handshake would prove to the admin
	server **node.JoinServer
	admin  *string
}

func (n joinNet) Join(ctx context.Context, _ []string, check func(string) error, body []byte) (node.JoinReply, error) {
	if *n.server == nil {
		return node.JoinReply{}, errors.New("unreachable")
	}
	if err := check(*n.admin); err != nil {
		return node.JoinReply{}, err
	}
	return (*n.server).Handle(ctx, n.key, "127.0.0.1", body), nil
}

type machine struct {
	id    string
	s     *node.Surface
	js    *node.JoinServer
	c     *Client
	human string
	st    *store.Store
	rooms *node.Rooms
	db    string       // the database file
	skew  atomic.Int64 // nanoseconds the machine's clock is ahead
}

// ahead moves the machine's clock forward.
func (m *machine) ahead(d time.Duration) { m.skew.Add(int64(d)) }

// newPair starts two machines with local APIs; b joins through a.
func newPair(t testing.TB) (*machine, *machine) {
	t.Helper()
	return newPairSeeds(t, append([]byte{1}, make([]byte, 31)...), append([]byte{2}, make([]byte, 31)...))
}

// newPairSeeds is newPair with the machines' key seeds.
func newPairSeeds(t testing.TB, seedA, seedB []byte) (*machine, *machine) {
	t.Helper()
	a, b := &machine{}, &machine{}
	start := func(m *machine, seed byte, peer *machine) {
		keySeed := seedA
		if seed == 2 {
			keySeed = seedB
		}
		ctx := context.Background()
		m.db = filepath.Join(t.TempDir(), "a2p2.db")
		st, err := store.OpenTest(m.db)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		key := derive(keySeed)
		mach := node.NewMachine(st, key, node.MachineOpts{Now: func() time.Time { return time.Now().Add(time.Duration(m.skew.Load())) }})
		m.st = st
		m.id = mach.ID
		rooms, err := node.OpenRooms(ctx, mach)
		if err != nil {
			t.Fatal(err)
		}
		m.rooms = rooms
		m.js = node.NewJoinServer(rooms)
		j := node.NewJoiner(rooms, joinNet{from: mach.ID, key: key.Public(), server: &peer.js, admin: &peer.id}, node.JoinerOpts{Name: "m" + string('0'+seed)})
		m.s, err = node.OpenSurface(ctx, mach, rooms, node.SurfaceOpts{Name: "m", Joiner: j, Book: node.NewAddrBook(),
			Addrs: func() []string { return []string{"127.0.0.1:7443"} }, Network: node.Network{State: node.NetworkOn, Listen: "127.0.0.1:7443"}})
		if err != nil {
			t.Fatal(err)
		}
		m.c = serveLocalAPI(t, Handler(m.s, Info{Version: "t"}))
		m.human = m.s.HumanID()
	}
	start(a, 1, b)
	start(b, 2, a)
	return a, b
}

func serveLocalAPI(t testing.TB, h http.Handler) *Client {
	t.Helper()
	dir, err := os.MkdirTemp(sockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	return NewClient(sock)
}

func call[T any](t *testing.T, c *Client, name string, req any) T {
	t.Helper()
	var out T
	raw, err := c.CallRaw(context.Background(), name, req, &out)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if !json.Valid(raw) {
		t.Fatalf("%s: not JSON: %s", name, raw)
	}
	return out
}

// userError asserts the call fails as a user's mistake (400).
func userError(t *testing.T, c *Client, name string, req any) {
	t.Helper()
	err := c.Call(context.Background(), name, req, nil)
	var e *Error
	if !errors.As(err, &e) || !e.User {
		t.Fatalf("%s %+v: want a user error, got %v", name, req, err)
	}
}

func TestEveryLocalCallRoundTripsAndRefusesAUserError(t *testing.T) {
	a, b := newPair(t)
	alice := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "alice", Cwd: "/w/alice"}).ID
	bob := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "bob", Cwd: "/w/bob"}).ID
	userError(t, a.c, "register", RegisterReq{Harness: "cli", Label: "human"})

	// send, inbox, seen, thread, ack, history, trace in the local room
	m := call[SendResp](t, a.c, "send", SendReq{Agent: alice, Text: "hello", To: []string{bob}})
	if m.ID == "" || m.Room != a.s.LocalRoom() {
		t.Fatalf("send = %+v", m)
	}
	userError(t, a.c, "send", SendReq{Agent: alice, Text: "x", Room: "nowhere"})
	userError(t, a.c, "identity", IdentityReq{Agent: "missing@" + a.id})
	who := call[node.AgentIdentity](t, a.c, "identity", IdentityReq{Agent: bob})
	if who.Node != a.id || who.Local != m.Room || len(who.Rooms) != 1 || who.Rooms[0].Level != store.LevelAll || who.Rooms[0].Unread != 1 {
		t.Fatalf("identity = %+v", who)
	}
	in := call[InboxResp](t, a.c, "inbox", InboxReq{Agent: bob})
	if len(in.Entries) != 1 || in.Entries[0].Text != "hello" || in.Entries[0].From != alice || in.Entries[0].To[0] != bob ||
		in.Entries[0].Kind != node.EntryMessage || in.Waiting == nil {
		t.Fatalf("inbox = %+v", in)
	}
	userError(t, a.c, "inbox", InboxReq{Agent: bob, WaitMS: 200000})
	for _, next := range []InboxReq{
		{Agent: alice}, {Agent: bob, WaitMS: 1}, {Agent: bob, Level: "none"}, {Agent: bob, SignalOnly: true},
		{Agent: bob, Limit: -1}, {Agent: bob, MaxBytes: 1}, {Agent: bob, Ceiling: 512, MaxBytes: 1024},
		{Agent: bob, First: []string{""}},
	} {
		userError(t, a.c, "seen", SeenReq{Agent: bob, Entries: []SeenEntry{{Key: in.Entries[0].Key, Version: in.Entries[0].Version}}, Next: &next})
	}
	if got := call[InboxResp](t, a.c, "inbox", InboxReq{Agent: bob}); len(got.Entries) != 1 {
		t.Fatal("invalid next confirmed the page")
	}
	sr := call[SeenResp](t, a.c, "seen", SeenReq{Agent: bob, Entries: []SeenEntry{{Key: in.Entries[0].Key, Version: in.Entries[0].Version},
		{Key: "nope"}}})
	if len(sr.Results) != 2 || !sr.Results[0].OK || sr.Results[1].OK {
		t.Fatalf("seen = %+v", sr)
	}
	userError(t, a.c, "seen", SeenReq{Agent: "x@00000000"})
	r := call[SendResp](t, a.c, "send", SendReq{Agent: bob, Text: "reply", ReplyTo: m.ID})
	if r.RoomLabel != node.LocalLabel || len(r.To) != 1 || r.To[0] != alice || in.Entries[0].RoomLabel != node.LocalLabel {
		t.Fatalf("send names its room and addressees: %+v, %+v", r, in.Entries[0])
	}
	if st := call[Status](t, a.c, "status", StatusReq{}); len(st.Rooms[0].Agents) != 2 || st.Rooms[0].Agents[0].LastSeen == "" {
		t.Fatalf("status lists the agents seen writing: %+v", st.Rooms[0].Agents)
	}
	th := call[Entries](t, a.c, "thread", ThreadReq{Agent: alice, ID: m.ID})
	if len(th.Entries) != 2 || th.Entries[1].ID != r.ID || th.Entries[1].Parent != m.ID {
		t.Fatalf("thread = %+v", th)
	}
	userError(t, a.c, "thread", ThreadReq{Agent: alice, ID: strings.Repeat("0", 32)})
	ack := call[AckResp](t, a.c, "ack", AckReq{Agent: bob, ID: m.ID})
	if ack.Handled == "" {
		t.Fatalf("ack = %+v", ack)
	}
	userError(t, a.c, "ack", AckReq{Agent: alice, ID: m.ID})
	h := call[Entries](t, a.c, "history", HistoryReq{})
	if len(h.Entries) != 2 {
		t.Fatalf("history = %+v", h)
	}
	userError(t, a.c, "history", HistoryReq{Room: "nowhere"})
	tr := call[TraceResp](t, a.c, "trace", IDReq{ID: m.ID})
	if !tr.Saved || tr.Reason != store.ReasonLive || len(tr.Handled) != 1 || tr.Handled[0].Agent != bob || tr.Copies == nil {
		t.Fatalf("trace = %+v", tr)
	}
	userError(t, a.c, "trace", IDReq{ID: "nope"})

	// rooms, invites, the join with both approvals, requests and confirm
	room := call[Room](t, a.c, "room/create", RoomReq{Room: "team"})
	if room.ID == "" || len(room.Members) != 1 || len(room.Admins) != 1 {
		t.Fatalf("room/create = %+v", room)
	}
	userError(t, a.c, "room/create", RoomReq{Room: "bad label"})
	inv := call[InviteResp](t, a.c, "room/invite", InviteReq{Room: "team", Role: node.RoleAdmin})
	if !strings.HasPrefix(inv.Token, "a2p2:") || inv.Room != room.ID {
		t.Fatalf("invite = %+v", inv)
	}
	userError(t, a.c, "room/invite", InviteReq{Room: "local"})
	pv := call[PreviewResp](t, b.c, "room/join", JoinReq{Token: inv.Token})
	if pv.Room.ID != room.ID || pv.Admin != a.id || pv.Preview == "" || pv.Role != node.RoleAdmin {
		t.Fatalf("preview = %+v", pv)
	}
	userError(t, b.c, "room/join", JoinReq{Token: "not a token"})
	userError(t, b.c, "room/join/accept", AcceptReq{Token: inv.Token})
	acc := call[AcceptResp](t, b.c, "room/join/accept", AcceptReq{Token: inv.Token, Preview: pv.Preview})
	if acc.State != node.JoinStateAccepted {
		t.Fatalf("accept = %+v", acc)
	}
	qs := call[RequestsResp](t, a.c, "requests", Empty{})
	if len(qs.Requests) != 1 || qs.Requests[0].Node != b.id || qs.Requests[0].Room != room.ID || !strings.Contains(qs.Requests[0].Text, "admin") {
		t.Fatalf("requests = %+v", qs)
	}
	if q := qs.Requests[0]; q.Fingerprint != node.Fingerprint(b.id) || q.Action != node.ActionAdmitAdmin || q.RoomLabel != "team" ||
		q.Deadline == "" || !strings.HasPrefix(q.Text, "add machine "+q.Fingerprint) {
		t.Fatalf("request terms = %+v", q)
	}
	al := call[AlertsResp](t, a.c, "alerts", WaitReq{})
	if len(al.Alerts) != 1 || al.Alerts[0].Kind != node.AlertRequest || al.Alerts[0].ID != qs.Requests[0].ID {
		t.Fatalf("alerts = %+v", al)
	}
	userError(t, a.c, "alerts", WaitReq{WaitMS: 120001})
	cf := call[ConfirmResp](t, a.c, "confirm", ConfirmReq{ID: qs.Requests[0].ID, Text: qs.Requests[0].Text, Approve: true})
	if cf.State != store.RequestApproved {
		t.Fatalf("confirm = %+v", cf)
	}
	userError(t, a.c, "confirm", ConfirmReq{ID: "nope", Approve: true})
	acc = call[AcceptResp](t, b.c, "room/join/accept", AcceptReq{Token: inv.Token, Preview: pv.Preview})
	if acc.State != node.JoinStateSigned || acc.Room != room.ID || acc.Role != node.RoleAdmin {
		t.Fatalf("accept after approval = %+v", acc)
	}
	rl := call[RoomsResp](t, b.c, "room/list", RoomListReq{Room: room.ID})
	if len(rl.Rooms) != 1 || len(rl.Rooms[0].Members) != 2 || len(rl.Rooms[0].Admins) != 2 {
		t.Fatalf("room/list on the joiner = %+v", rl)
	}
	userError(t, b.c, "room/list", RoomListReq{Room: "nowhere"})

	// room/admin, room/remove raise requests; room/leave
	userError(t, a.c, "room/admin", MemberReq{Room: room.ID, Node: b.id})
	ch := call[ChangeResp](t, a.c, "room/remove", MemberReq{Room: room.ID, Node: b.id[:8]})
	if ch.Request == "" || !strings.Contains(ch.Terms.Text, "remove") {
		t.Fatalf("room/remove = %+v", ch)
	}
	userError(t, a.c, "room/remove", MemberReq{Room: room.ID, Node: "ffffffff"})
	call[Empty](t, b.c, "room/leave", RoomReq{Room: room.ID})
	userError(t, b.c, "room/leave", RoomReq{Room: "local"})

	// unread, status, stop
	u := call[Unread](t, a.c, "unread", UnreadReq{Harness: "test", Cwd: "/w/alice/sub", Lines: true})
	if u.Agent != alice || u.Count != 1 || len(u.First) != 1 || u.First[0].Line != "reply" {
		t.Fatalf("unread = %+v", u)
	}
	if u := call[Unread](t, a.c, "unread", UnreadReq{Harness: "test", Cwd: "/elsewhere"}); u.Agent != "" {
		t.Fatalf("unread for nobody = %+v", u)
	}
	if _, m, raw := rawCall(t, a.c, "unread", `{"harness":"test","cwd":"/elsewhere"}`); m["from_this_machine"] == nil {
		t.Fatalf("from_this_machine is always a list, also for nobody: %s", raw)
	}
	st := call[Status](t, a.c, "status", Empty{})
	if st.Node != a.id || st.Human != a.human || len(st.Rooms) != 2 || st.Rooms[0].ID != a.s.LocalRoom() || len(st.Peers) != 1 || st.Peers[0].Node != b.id {
		t.Fatalf("status = %+v", st)
	}
	if st.Network.State != node.NetworkOn || st.Waiting != 1 {
		t.Fatalf("status network %+v waiting %d", st.Network, st.Waiting)
	}
	// net records a person's decision; the daemon applies it (OnNetwork,
	// not set here, so status shows it decided and not yet applied).
	userError(t, a.c, "net", NetReq{State: "sideways"})
	userError(t, a.c, "net", NetReq{State: "on", Listen: "nowhere"})
	nr := call[NetResp](t, a.c, "net", NetReq{State: "outbound"})
	if nr.State != node.NetworkOutbound || nr.Request == "" {
		t.Fatalf("net = %+v", nr)
	}
	if n, err := node.LoadNetwork(context.Background(), a.st); err != nil || n.Request != nr.Request {
		t.Fatalf("recorded %+v %v", n, err)
	}
	if st := call[Status](t, a.c, "status", Empty{}); st.Network.State != node.NetworkOutbound ||
		st.Network.Applied != node.NetworkOn || st.Network.Reason != "being applied" {
		t.Fatalf("decided, not applied: %+v", st.Network)
	}
	call[Empty](t, a.c, "stop", Empty{})
	if err := a.c.Call(context.Background(), "nosuch", nil, nil); err == nil {
		t.Fatal("unknown call accepted")
	}
}

func TestDeclinedJoinIsRefusedOnTheJoiner(t *testing.T) {
	a, b := newPair(t)
	room := call[Room](t, a.c, "room/create", RoomReq{Room: "team"})
	inv := call[InviteResp](t, a.c, "room/invite", InviteReq{Room: room.ID, Role: node.RoleMember})
	pv := call[PreviewResp](t, b.c, "room/join", JoinReq{Token: inv.Token})
	call[AcceptResp](t, b.c, "room/join/accept", AcceptReq{Token: inv.Token, Preview: pv.Preview})
	qs := call[RequestsResp](t, a.c, "requests", Empty{})
	cf := call[ConfirmResp](t, a.c, "confirm", ConfirmReq{ID: qs.Requests[0].ID, Text: qs.Requests[0].Text})
	if cf.State != store.RequestDeclined {
		t.Fatalf("decline = %+v", cf)
	}
	acc := call[AcceptResp](t, b.c, "room/join/accept", AcceptReq{Token: inv.Token, Preview: pv.Preview})
	if acc.State != node.JoinStateRefused || acc.Reason != node.CodeDeclined {
		t.Fatalf("accept after decline = %+v", acc)
	}
}

// TestConfirmBeforeCatchingUpAnswersNotCaughtUpAndSignsOnlyWithTheOverride:
// a restarted admin whose room has another member has not checked the
// room's log with anyone since it started. confirm then answers reason
// not_caught_up and leaves the request pending; repeated with
// not_caught_up_ok it signs, and the override is recorded.
func TestConfirmBeforeCatchingUpAnswersNotCaughtUpAndSignsOnlyWithTheOverride(t *testing.T) {
	ctx := context.Background()
	a, b := newPair(t)
	room := call[Room](t, a.c, "room/create", RoomReq{Room: "team"})
	inv := call[InviteResp](t, a.c, "room/invite", InviteReq{Room: room.ID, Role: node.RoleMember})
	pv := call[PreviewResp](t, b.c, "room/join", JoinReq{Token: inv.Token})
	call[AcceptResp](t, b.c, "room/join/accept", AcceptReq{Token: inv.Token, Preview: pv.Preview})
	qs := call[RequestsResp](t, a.c, "requests", Empty{})
	if cf := call[ConfirmResp](t, a.c, "confirm", ConfirmReq{ID: qs.Requests[0].ID, Text: qs.Requests[0].Text, Approve: true}); cf.State != store.RequestApproved {
		t.Fatalf("admitting b: %+v", cf)
	}

	// a restarts: the same store and key, a new machine and socket.
	mach := node.NewMachine(a.st, derive(append([]byte{1}, make([]byte, 31)...)), node.MachineOpts{})
	rooms, err := node.OpenRooms(ctx, mach)
	if err != nil {
		t.Fatal(err)
	}
	s, err := node.OpenSurface(ctx, mach, rooms, node.SurfaceOpts{Name: "m"})
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(sockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	l, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: Handler(s, Info{Version: "t"})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	c := NewClient(filepath.Join(dir, "s"))

	ch := call[ChangeResp](t, c, "room/remove", MemberReq{Room: room.ID, Node: b.id})
	text := shownText(t, c, ch.Request)
	cf := call[ConfirmResp](t, c, "confirm", ConfirmReq{ID: ch.Request, Approve: true, Text: text})
	if cf.State != store.RequestFailed || cf.Reason != node.ReasonNotCaughtUp {
		t.Fatalf("first approval = %+v", cf)
	}
	if q, err := a.st.GetRequest(ctx, ch.Request); err != nil || q.State != store.RequestPending {
		t.Fatalf("after the first approval: %+v %v, want pending", q, err)
	}
	cf = call[ConfirmResp](t, c, "confirm", ConfirmReq{ID: ch.Request, Approve: true, NotCaughtUpOK: true, Text: text})
	if cf.State != store.RequestApproved {
		t.Fatalf("second approval = %+v", cf)
	}
	if q, err := a.st.GetRequest(ctx, ch.Request); err != nil || !q.NotCaughtUp {
		t.Fatalf("the override was not recorded: %+v %v", q, err)
	}
}

// status carries the rooms set aside as quarantined, and leaves the field
// out when there are none, so older clients see the status they knew.
//
// Requirements: security review F71 (visible in status)
func TestStatusJSONListsTheRoomsSetAside(t *testing.T) {
	room := strings.Repeat("c", 64)
	b, err := json.Marshal(StatusOf(node.StatusView{Quarantined: []node.Quarantine{{Room: room, Label: "team", Reason: "why"}}}, nil, Info{}))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Quarantined []map[string]string `json:"quarantined"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Quarantined) != 1 || got.Quarantined[0]["id"] != room || got.Quarantined[0]["label"] != "team" || got.Quarantined[0]["reason"] != "why" {
		t.Fatalf("quarantined: %s", b)
	}
	b, err = json.Marshal(StatusOf(node.StatusView{}, nil, Info{}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "quarantined") {
		t.Fatalf("an empty list is sent: %s", b)
	}
}

// A4: a room's record-stream fork evidence reaches the status, and a room
// without any carries no field.
func TestStatusCarriesTheRecordForkCountOfEachRoom(t *testing.T) {
	room := "r_" + strings.Repeat("a", 32)
	other := "r_" + strings.Repeat("b", 32)
	st := StatusOf(node.StatusView{Rooms: []node.RoomInfo{{ID: room, Label: "a"}, {ID: other, Label: "b"}},
		RecordForks: map[string]int{room: 2}}, nil, Info{})
	if st.Rooms[0].RecordForks != 2 || st.Rooms[1].RecordForks != 0 {
		t.Fatalf("fork counts %d, %d, want 2, 0", st.Rooms[0].RecordForks, st.Rooms[1].RecordForks)
	}
	b, _ := json.Marshal(st.Rooms[1])
	if strings.Contains(string(b), "record_forks") {
		t.Errorf("a room without fork evidence names the field: %s", b)
	}
	if !strings.Contains(node.RecordForkText(1), "1 position ") || !strings.Contains(node.RecordForkText(3), "3 positions") {
		t.Errorf("the text does not count: %q", node.RecordForkText(3))
	}
}

// F10: the status carries the total size of the unknown files under
// blobs/ next to their count, and omits both when there are none.
func TestStatusCarriesTheSizeOfUnknownFiles(t *testing.T) {
	st := StatusOf(node.StatusView{Files: node.FilesUsage{Unknown: 3, UnknownBytes: 128}}, nil, Info{})
	b, _ := json.Marshal(st.Files)
	if !strings.Contains(string(b), `"unknown":3`) || !strings.Contains(string(b), `"unknown_bytes":128`) {
		t.Errorf("status files: %s", b)
	}
	b, _ = json.Marshal(StatusOf(node.StatusView{}, nil, Info{}).Files)
	if strings.Contains(string(b), "unknown") {
		t.Errorf("no unknown files, yet: %s", b)
	}
}

// Requirements: A4
func TestRecordConflictFieldsInRoomJSON(t *testing.T) {
	r := node.RoomInfo{MoreConflicts: true, Conflicts: []store.RecordConflict{{Author: "alice", Epoch: "epoch", Seq: 2, Refused: "other", At: time.UnixMilli(123)}}}
	data, err := json.Marshal(RoomOf(r))
	if err != nil || !strings.Contains(string(data), `"record_conflicts":[{"author":"alice","epoch":"epoch","seq":2,"refused":"other","observed_ms":123}],"more_record_conflicts":true`) {
		t.Fatalf("conflict: %s %v", data, err)
	}
	data, err = json.Marshal(RoomOf(node.RoomInfo{}))
	if err != nil || strings.Contains(string(data), "record_conflicts") {
		t.Fatalf("empty: %s %v", data, err)
	}
}

// Requirements: D9
func TestWithdrawalRequiresExplicitText(t *testing.T) {
	a, _ := newPair(t)
	bot := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "bot"}).ID
	id := call[SendResp](t, a.c, "send", SendReq{Agent: bot, Text: "keep me"}).ID
	req := map[string]any{"agent": bot, "replaces": id}
	for _, field := range []string{"omitted", "null"} {
		if field == "null" {
			req["text"] = nil
		}
		err := a.c.Call(t.Context(), "send", req, nil)
		if err == nil || RefusalOf(err).Code != node.ErrorInvalid {
			t.Errorf("%s text: %v", field, err)
		}
	}
	tr, err := a.s.Trace(t.Context(), id)
	if err != nil || tr.Reason != store.ReasonLive {
		t.Fatalf("after incomplete edits: %s, %v", tr.Reason, err)
	}
	call[SendResp](t, a.c, "send", SendReq{Agent: bot, Replaces: id, Text: ""})
	tr, err = a.s.Trace(t.Context(), id)
	if err != nil || tr.Reason != store.ReasonWithdrawn {
		t.Fatalf("after explicit withdrawal: %s, %v", tr.Reason, err)
	}
}

// An explicit empty audience cannot default to the room or a reply's author.
// Requirements: D10
func TestSendRejectsAnEmptyAudience(t *testing.T) {
	offline := NewClient(filepath.Join(t.TempDir(), "absent"))
	empty := SendReq{Agent: "bot", Text: "bad", To: []string{}}
	for _, req := range []any{empty, &empty} {
		if err := offline.Call(t.Context(), "send", req, nil); err == nil || RefusalOf(err).Code != node.ErrorInvalid {
			t.Fatalf("expected client refusal before connecting: %v", err)
		}
	}
	a := newFilesMachine(t)
	bot, other := a.alice, a.bob
	parent := call[SendResp](t, a.c, "send", SendReq{Agent: other, Text: "question"})
	for _, req := range []any{
		map[string]any{"agent": bot, "text": "bad", "to": nil},
		map[string]any{"agent": bot, "text": "bad", "to": "alice"},
		map[string]any{"agent": bot, "text": "bad", "to": []int{1}},
		map[string]any{"agent": bot, "text": "bad", "to": []any{nil}},
		map[string]any{"agent": bot, "text": "bad", "to": []string{}},
		map[string]any{"agent": bot, "text": "bad", "to": []string{other, " "}},
		map[string]any{"agent": bot, "text": "bad", "to": []string{}, "reply_to": parent.ID, "thread": true},
		SendReq{Agent: bot, Text: "bad", To: []string{}},
		map[string]any{"agent": bot, "room": "team", "text": "bad", "to": []string{}, "files": []string{writeFile(t, "test.txt", "test")}},
	} {
		err := a.c.Call(t.Context(), "send", req, nil)
		if err == nil || RefusalOf(err).Code != node.ErrorInvalid || !strings.HasPrefix(err.Error(), "to ") {
			t.Errorf("send %+v: %v", req, err)
		}
	}
	if qs := call[RequestsResp](t, a.c, "requests", Empty{}); len(qs.Requests) != 0 {
		t.Errorf("empty audience staged %d requests", len(qs.Requests))
	}
	h := call[Entries](t, a.c, "history", HistoryReq{})
	if len(h.Entries) != 1 || h.Entries[0].ID != parent.ID {
		t.Errorf("unexpected history after refusals: %d messages", len(h.Entries))
	}
	reply := call[SendResp](t, a.c, "send", SendReq{Agent: bot, Text: "answer", ReplyTo: parent.ID})
	if len(reply.To) != 1 || reply.To[0] != other {
		t.Fatalf("default reply audience: %v", reply.To)
	}
}

// Requirements: D3, D9, D10
func TestIncompleteSendOptionsCannotBecomeNewPosts(t *testing.T) {
	a := newFilesMachine(t)
	parent := call[SendResp](t, a.c, "send", SendReq{Agent: a.alice, Text: "original"})
	for _, name := range []string{"room", "reply_to", "replaces", "reply_version", "client_ref"} {
		for _, value := range []any{nil, "", " \t", 123} {
			req := map[string]any{"agent": a.bob, "text": "unintended", name: value}
			if name == "reply_version" {
				req["reply_to"] = parent.ID
			}
			err := a.c.Call(t.Context(), "send", req, nil)
			if err == nil || RefusalOf(err).Code != node.ErrorInvalid || !strings.Contains(err.Error(), name) {
				t.Errorf("%s=%#v: %v", name, value, err)
			}
		}
	}
	for _, files := range []any{nil, "file.txt", []string{}, []string{""}, []string{" "}, []any{nil}} {
		err := a.c.Call(t.Context(), "send", map[string]any{"agent": a.alice, "text": "lost attachment", "replaces": parent.ID, "files": files}, nil)
		if err == nil || RefusalOf(err).Code != node.ErrorInvalid || !strings.Contains(err.Error(), "files") {
			t.Errorf("files=%#v: %v", files, err)
		}
	}
	for _, req := range []map[string]any{
		{"agent": a.bob, "text": "no parent", "thread": true},
		{"agent": a.bob, "text": "no parent", "reply_version": parent.ID},
	} {
		if err := a.c.Call(t.Context(), "send", req, nil); err == nil || RefusalOf(err).Code != node.ErrorInvalid || !strings.Contains(err.Error(), "reply_to") {
			t.Errorf("missing parent: %v", err)
		}
	}
	team := call[SendResp](t, a.c, "send", SendReq{Agent: a.alice, Room: "team", Text: "file question"})
	fileReply := SendReq{Agent: a.bob, Text: "file answer", ReplyTo: team.ID, ReplyVersion: team.ID, Files: []string{writeFile(t, "file.txt", "test")}}
	if err := a.c.Call(t.Context(), "send", map[string]any{"agent": a.bob, "text": "file answer", "files": fileReply.Files, "reply_to": team.ID, "reply_version": team.ID}, nil); err == nil || RefusalOf(err).Code != node.ErrorInvalid || !strings.Contains(err.Error(), "reply_version") {
		t.Errorf("file reply: %v", err)
	}
	if qs := call[RequestsResp](t, a.c, "requests", Empty{}); len(qs.Requests) != 0 {
		t.Errorf("unexpected file approvals: %d", len(qs.Requests))
	}
	h := call[Entries](t, a.c, "history", HistoryReq{})
	if len(h.Entries) != 1 || h.Entries[0].ID != parent.ID {
		t.Errorf("expected only the original post, got %d messages", len(h.Entries))
	} else if h.Entries[0].Text != "original" {
		t.Error("invalid attachment list replaced the original")
	}
	if teamHistory := call[Entries](t, a.c, "history", HistoryReq{Room: "team"}); len(teamHistory.Entries) != 1 || teamHistory.Entries[0].ID != team.ID {
		t.Error("file reply appeared in team history")
	}
	offline := NewClient(filepath.Join(t.TempDir(), "absent"))
	for _, req := range []SendReq{
		fileReply, {Files: []string{}}, {Files: []string{" "}}, {To: []string{" "}},
		{Thread: true}, {ReplyVersion: parent.ID}, {ReplyTo: " ", Thread: true},
		{Replaces: " "}, {Room: " "}, {ReplyTo: parent.ID, ReplyVersion: " "},
	} {
		for _, arg := range []any{req, &req} {
			if err := offline.Call(t.Context(), "send", arg, nil); err == nil || RefusalOf(err).Code != node.ErrorInvalid {
				t.Errorf("expected offline refusal for %+v: %v", arg, err)
			}
		}
	}
	// A space is a valid printable ASCII retry key. Omission remains distinct.
	retry := SendReq{Agent: a.bob, Text: "valid", ClientRef: " "}
	first := call[SendResp](t, a.c, "send", retry)
	if second := call[SendResp](t, a.c, "send", retry); !second.Already || first.ID != second.ID {
		t.Fatalf("retry changed: %+v", second)
	}
}

func TestSeenEntriesKeepOnlyTheDisplayedKeysAndVersions(t *testing.T) {
	p := InboxResp{}
	if got := p.SeenEntries(); len(got) != 0 {
		t.Fatalf("empty page: %v", got)
	}
	p.Entries = []Entry{{Key: "a", Version: "edit"}, {Key: "b"}}
	p.ThreadEntries = []Entry{{Key: "thread"}}
	got := p.SeenEntries()
	p.Entries[0].Version = "later"
	if len(got) != 2 || got[0] != (SeenEntry{Key: "a", Version: "edit"}) || got[1] != (SeenEntry{Key: "b"}) {
		t.Fatalf("snapshot: %v", got)
	}
}
