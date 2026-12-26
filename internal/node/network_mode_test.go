package node

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
	_ "modernc.org/sqlite"
)

func newSurfKey(t *testing.T, b byte, net Network, tr wire.JoinTransport, addrs []string) *surfEnv {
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

func (r *recordingJoins) Join(_ context.Context, addrs []string, _ func(string) error, _ []byte) (wire.JoinReply, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, addrs)
	return wire.JoinReply{}, errors.New("recording transport: no machine answers")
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
