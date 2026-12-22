package node

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"github.com/wallter/a2p2/internal/display"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	_ "modernc.org/sqlite"
)

func newSurfKey(t *testing.T, b byte, net Network, tr JoinTransport, addrs []string) *surfEnv {
	t.Helper()
	seed := make([]byte, 32)
	seed[0] = b
	e := &surfEnv{t: t, path: filepath.Join(t.TempDir(), "a2p2.db"), key: derive(seed),
		net: net, tr: tr, addrs: addrs}
	e.open()
	return e
}

type recordingJoins struct {
	mu    sync.Mutex
	calls [][]string
}

func (r *recordingJoins) Join(_ context.Context, addrs []string, _ func(string) error, _ []byte) (JoinReply, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, addrs)
	return JoinReply{}, errors.New("recording transport: no machine answers")
}

func (r *recordingJoins) n() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func TestNetworkingIsOffUntilAPersonsDecisionIsRecorded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	if n, err := LoadNetwork(ctx, e.st); err != nil || n.State != NetworkOff || n.Request != "" {
		t.Fatalf("no decision: %+v %v", n, err)
	}
	if _, err := e.s.SetNetwork(ctx, Network{State: NetworkOn, Listen: "not an address"}); !isUser(err) {
		t.Fatalf("bad address: %v", err)
	}
	if _, err := e.s.SetNetwork(ctx, Network{State: "sideways"}); !isUser(err) {
		t.Fatalf("bad state: %v", err)
	}
	for _, want := range []Network{{State: NetworkOn, Listen: "127.0.0.1:7423"}, {State: NetworkOutbound}, {State: NetworkOff}} {
		got, err := e.s.SetNetwork(ctx, want)
		if err != nil || got.Request == "" {
			t.Fatalf("set %+v: %+v %v", want, got, err)
		}
		if n, err := LoadNetwork(ctx, e.st); err != nil || n != got {
			t.Fatalf("load after %+v: %+v %v", want, n, err)
		}
	}

	qs, err := e.st.Requests(ctx, "", store.RequestApproved)
	if err != nil || len(qs) != 3 {
		t.Fatalf("decisions: %+v %v", qs, err)
	}
	for _, q := range qs {
		if q.Kind != store.RequestNetwork || q.DecidedAt.IsZero() {
			t.Fatalf("decision row: %+v", q)
		}
	}
	if pending, _ := e.st.Requests(ctx, "", store.RequestPending); len(pending) != 0 {
		t.Fatalf("a decision waits: %+v", pending)
	}

	on := qs[0]
	for _, q := range qs {
		if q.Action == NetworkOn {
			on = q
		}
	}
	if v, err := e.s.Describe(ctx, on); err != nil || !strings.Contains(v.Text, "listen for other machines on 127.0.0.1:7423") {
		t.Fatalf("network decision text: %+v %v", v, err)
	}
}

func TestNetworkingOffDialsNothingAndOutboundDials(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	admin := newSurfKey(t, 1, Network{State: NetworkOn, Listen: "127.0.0.1:7423"}, nil, []string{"127.0.0.1:7423"})
	if _, err := admin.s.CreateRoom(ctx, "team"); err != nil {
		t.Fatal(err)
	}
	inv, err := admin.s.Invite(ctx, "team", "member", false)
	if err != nil {
		t.Fatal(err)
	}

	off := &recordingJoins{}
	j := newSurfKey(t, 2, Network{State: NetworkOff}, off, nil)
	_, err = j.s.JoinPreview(ctx, inv.Token)
	if !isUser(err) || !strings.Contains(err.Error(), "networking is off") {
		t.Fatalf("preview with networking off: %v", err)
	}
	if _, err := j.s.JoinAccept(ctx, inv.Token, "pv", 0); !isUser(err) || !strings.Contains(err.Error(), "networking is off") {
		t.Fatalf("accept with networking off: %v", err)
	}
	if o, err := j.s.ResumeJoins(ctx, 0); err != nil || o != nil {
		t.Fatalf("resume with networking off: %+v %v", o, err)
	}
	if _, err := j.s.CreateRoom(ctx, "mine"); err != nil {
		t.Fatal(err)
	}
	if _, err := j.s.Invite(ctx, "mine", "member", false); !isUser(err) || !strings.Contains(err.Error(), "networking is off") {
		t.Fatalf("invite with networking off: %v", err)
	}
	alone := newSurfKey(t, 3, Network{State: NetworkOn, Listen: "0.0.0.0:7423"}, nil, nil)
	if _, err := alone.s.CreateRoom(ctx, "mine"); err != nil {
		t.Fatal(err)
	}
	if _, err := alone.s.Invite(ctx, "mine", "member", false); !isUser(err) || !strings.Contains(err.Error(), "knows no address of its own") {
		t.Fatalf("invite without an address: %v", err)
	}
	if off.n() != 0 {
		t.Fatalf("networking off dialled: %v", off.calls)
	}

	out := &recordingJoins{}
	o := newSurfKey(t, 3, Network{State: NetworkOutbound}, out, nil)
	if _, err := o.s.JoinPreview(ctx, inv.Token); err == nil || isUser(err) && strings.Contains(err.Error(), "networking is off") {
		t.Fatalf("outbound preview: %v", err)
	}
	if out.n() == 0 {
		t.Fatal("outbound did not dial the admin machine")
	}
	if _, err := o.s.CreateRoom(ctx, "mine"); err != nil {
		t.Fatal(err)
	}
	if _, err := o.s.Invite(ctx, "mine", "member", false); !isUser(err) || !strings.Contains(err.Error(), "only dials out") {
		t.Fatalf("invite without a listener: %v", err)
	}
}

func loadV02(t *testing.T) string {
	t.Helper()

	b := []byte(`CREATE TABLE meta (key TEXT PRIMARY KEY, value INTEGER NOT NULL);
CREATE TABLE messages (n INTEGER PRIMARY KEY AUTOINCREMENT, id TEXT NOT NULL);
PRAGMA user_version = 1;`)
	path := filepath.Join(t.TempDir(), "a2p2.db")
	db, err := sql.Open("sqlite", store.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(string(b)); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestADatabaseOfV02IsRefusedAtOpen(t *testing.T) {
	t.Parallel()

	path := loadV02(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := store.Open(path); err == nil {
		st.Close()
		t.Fatal("a database of 0.2 was opened")
	} else if !errors.Is(err, store.ErrOldDatabase) {
		t.Fatalf("open: %v", err)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Fatal("the old database was changed")
	}
}

func TestHistoryPagesInTheOrderWrittenAndABoundaryWithdrawnSinceStillWorks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	e := newSurf(t)
	at := time.Now().Truncate(time.Millisecond)
	e.now = func() time.Time { return at }
	e.restart()
	alice := e.agent("alice")
	var ids []string
	for i := 0; i < 5; i++ {
		ids = append(ids, e.send(SendInput{Agent: alice, Text: "m" + string(rune('0'+i))}).ID)
	}
	page := func(before string, n int) []string {
		t.Helper()
		es, err := e.s.History(ctx, "", "", before, n)
		if err != nil {
			t.Fatalf("history before %q: %v", before, err)
		}
		var out []string
		for _, x := range es {
			out = append(out, x.ID)
		}
		return out
	}
	if got := page("", 2); strings.Join(got, ",") != strings.Join(ids[3:], ",") {
		t.Fatalf("newest page %v, want %v", got, ids[3:])
	}

	e.send(SendInput{Agent: alice, Replaces: ids[3]})
	if got := page(ids[3], 2); strings.Join(got, ",") != strings.Join(ids[1:3], ",") {
		t.Fatalf("page before a withdrawn boundary %v, want %v", got, ids[1:3])
	}
	if got := page("", 10); strings.Join(got, ",") != strings.Join([]string{ids[0], ids[1], ids[2], ids[4]}, ",") {
		t.Fatalf("all %v", got)
	}
	if got := page(ids[1], 10); strings.Join(got, ",") != ids[0] {
		t.Fatalf("first page %v", got)
	}
	if _, err := e.s.History(ctx, "", "", strings.Repeat("a", 32), 2); !isUser(err) {
		t.Fatalf("unknown boundary: %v", err)
	}
}

func putHeaderOnly(t *testing.T, e *surfEnv, created time.Time) string {
	t.Helper()
	rec, err := core.NewRecord(e.key, core.RecordFields{Room: e.s.LocalRoom(), Epoch: "00000000000000e1", Seq: 1,
		Kind: core.KindMessage, Agent: "alice", Created: created, Text: "lost text"})
	if err != nil {
		t.Fatal(err)
	}
	v, err := rec.WithoutBody().Verified(testKeys)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := e.st.PutRecord(context.Background(), v, store.PutOpts{Now: time.Now(), MayRead: true}); err != nil || out != store.OutcomeStored {
		t.Fatalf("put: %s %v", out, err)
	}
	return rec.ID()
}

func TestTraceSavedMeansTheHeaderIsHeldAndAnUnknownIDIsAnError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	e.agent("alice")
	id := putHeaderOnly(t, e, time.Now())
	tr, err := e.s.Trace(ctx, id)
	if err != nil || !tr.Saved || tr.Reason != store.ReasonMissing {
		t.Fatalf("header-only trace: %+v %v", tr, err)
	}
	if _, err := e.s.Trace(ctx, strings.Repeat("b", 32)); !isUser(err) || !strings.Contains(err.Error(), "no message") {
		t.Fatalf("unknown id: %v", err)
	}
}

func TestTextMissingForADayIsAnAlert(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	e.agent("alice")
	fresh := putHeaderOnly(t, e, time.Now().Add(-time.Hour))
	as, err := e.s.Alerts(ctx, 0)
	if err != nil || len(as) != 0 {
		t.Fatalf("an hour missing: %+v %v", as, err)
	}
	e2 := newSurfKey(t, 9, Network{}, nil, nil)
	e2.agent("alice")
	old := putHeaderOnly(t, e2, time.Now().Add(-25*time.Hour))
	as, err = e2.s.Alerts(ctx, 0)
	if err != nil || len(as) != 1 || as[0].Kind != AlertMissing || as[0].ID != old || as[0].Room != e2.s.LocalRoom() {
		t.Fatalf("a day missing: %+v %v (fresh %s)", as, err, fresh)
	}
}

func TestRequestTextNamesTheFullFingerprintAndEachTerm(t *testing.T) {
	t.Parallel()
	node := strings.Repeat("c8a48e29", 8)
	fp := Fingerprint(node)
	if len(strings.Fields(fp)) != 16 || strings.ReplaceAll(fp, " ", "") != node {
		t.Fatalf("fingerprint %q", fp)
	}
	for _, tc := range []struct {
		q    store.Request
		want string
	}{
		{store.Request{Kind: "add", Action: ActionAdmitAdmin, Room: "r_1", Node: node, Name: "box", History: true},
			"add machine " + fp + " (" + display.Isolate("box") + ") to room " + display.Isolate("team") + " (r_1) as an admin, with earlier history"},
		{store.Request{Kind: "admin", Action: ActionAdmitAdmin, Room: "r_1", Node: node, Name: "box", History: true},
			"add machine " + fp + " (" + display.Isolate("box") + ") to room " + display.Isolate("team") + " (r_1) as an admin, with earlier history"},
		{store.Request{Kind: "add", Action: ActionAdmit, Room: "r_1", Node: node, Name: "box"},
			"add machine " + fp + " (" + display.Isolate("box") + ") to room " + display.Isolate("team") + " (r_1) as a member, without earlier history"},
		{store.Request{Kind: "admin", Action: ActionPromote, Room: "r_1", Node: node, Name: "box"},
			"make machine " + fp + " (" + display.Isolate("box") + "), a member of room " + display.Isolate("team") + " (r_1), an admin"},
		{store.Request{Kind: "remove", Action: ActionRemove, Room: "r_1", Node: node},
			"remove machine " + fp + " from room " + display.Isolate("team") + " (r_1)"},
		{store.Request{Kind: "add", Action: ActionRejoin, Room: "r_1", Node: node, Name: "box", Role: "member", History: true},
			"let machine " + fp + " (" + display.Isolate("box") + "), already a member of room " + display.Isolate("team") + " (r_1) as a member, with earlier history, " +
				"fetch the room's log again; approving changes nothing"},
	} {
		if got := requestText(tc.q, "team", nil); got != tc.want {
			t.Errorf("%s/%s:\n got %q\nwant %q", tc.q.Kind, tc.q.Action, got, tc.want)
		}
	}
}

func TestQuestionsForThePersonAreListedUntilAnsweredWhateverTheBacklog(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice := e.agent("alice")
	human := e.s.HumanID()
	for i := 0; i < MaxInboxLimit+5; i++ {
		e.send(SendInput{Agent: alice, Text: "noise", To: []string{Everyone}})
	}
	q1 := e.send(SendInput{Agent: alice, Text: "Choose a branch", To: []string{human}})
	q2 := e.send(SendInput{Agent: alice, Text: "Ship?", Choices: []string{"yes", "no"}, To: []string{human}})
	ids := func() []string {
		qs, err := e.s.Questions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, q := range qs {
			out = append(out, q.ID)
		}
		return out
	}

	if got := ids(); len(got) != 2 || !slices.Contains(got, q1.ID) || !slices.Contains(got, q2.ID) {
		t.Fatalf("questions %v, want %s %s", got, q1.ID, q2.ID)
	}

	e.send(SendInput{Agent: human, ReplyTo: q1.ID, Text: "main"})
	qs, _ := e.s.Questions(ctx)
	i := slices.IndexFunc(qs, func(q Entry) bool { return q.ID == q1.ID })
	if err := e.s.Listed(ctx, human, qs); err != nil {
		t.Fatal(err)
	}
	if res, err := e.s.Seen(ctx, human, []store.Read{{Key: qs[i].Key, Version: qs[i].Version}}); err != nil || !res[0].Confirmed {
		t.Fatalf("seen: %+v %v", res, err)
	}
	if got := ids(); len(got) != 1 || got[0] != q2.ID {
		t.Fatalf("after answering: %v", got)
	}
}

func TestAnOutboundOnlyMachineCannotInviteAndIsToldToUseTheHub(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	o := newSurfKey(t, 4, Network{State: NetworkOutbound}, &recordingJoins{}, nil)
	if _, err := o.s.CreateRoom(ctx, "mine"); err != nil {
		t.Fatal(err)
	}
	_, err := o.s.Invite(ctx, "mine", "member", false)
	var ue *UserError
	if !errors.As(err, &ue) || ue.Code != ErrorNetworkingOff || ue.Msg != InviteOutboundText {
		t.Fatalf("invite from an outbound-only machine: %#v", err)
	}
	if !strings.Contains(ue.Msg, "issue the invite from the hub") {
		t.Fatal(ue.Msg)
	}

	off := newSurfKey(t, 5, Network{State: NetworkOff}, &recordingJoins{}, nil)
	if _, err := off.s.CreateRoom(ctx, "mine"); err != nil {
		t.Fatal(err)
	}
	if _, err := off.s.Invite(ctx, "mine", "member", false); err == nil || strings.Contains(err.Error(), "only dials out") {
		t.Fatalf("invite with networking off: %v", err)
	}
}

func TestARoomCreatedOnAnOutboundOnlyMachineSaysNoOneCanJoinYet(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	o := newSurfKey(t, 6, Network{State: NetworkOutbound}, &recordingJoins{}, nil)
	info, err := o.s.CreateRoom(ctx, "mine")
	if err != nil || info.Note != RoomOutboundNote {
		t.Fatalf("outbound-only: %q %v", info.Note, err)
	}
	l := newSurfKey(t, 7, Network{State: NetworkOn, Listen: "127.0.0.1:7423"}, nil, []string{"127.0.0.1:7423"})
	if info, err := l.s.CreateRoom(ctx, "mine"); err != nil || info.Note != "" {
		t.Fatalf("listening: %q %v", info.Note, err)
	}
}

func TestAnInviteAndANewRoomOnAMachineWhoseListenerFailedGetTheOutboundGuidance(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	o := newSurfKey(t, 8, Network{State: NetworkOn, Listen: "127.0.0.1:7423"}, &recordingJoins{}, nil)
	o.s.fault = func() string { return "not listening: address in use" }
	info, err := o.s.CreateRoom(ctx, "mine")
	if err != nil || info.Note != RoomOutboundNote {
		t.Fatalf("create: %q %v", info.Note, err)
	}
	_, err = o.s.Invite(ctx, "mine", "member", false)
	if err == nil {
		t.Fatal("invited with a listener that failed")
	}
	fault, port, hub := strings.Index(err.Error(), "not listening: address in use"), strings.Index(err.Error(), "a2p2 net on HOST:PORT"),
		strings.Index(err.Error(), "from the hub")
	if fault < 0 || port < fault || hub < port {
		t.Fatalf("invite: %v; want the fault, then another port, then the hub", err)
	}
}
