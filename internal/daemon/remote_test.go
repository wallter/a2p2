package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/surfacetest"
)

// remoteTest is a stand-in for the permissions of one daemon.
type remoteTest struct {
	link    atomic.Pointer[remote.Link]
	mu      sync.Mutex
	allowed []string
	changed chan struct{}
}

func withRemote(m *machine) *remoteTest {
	r := &remoteTest{changed: make(chan struct{}, 1)}
	side := remoteSide{changed: r.changed}
	side.link = func(l remote.Link) { r.link.Store(&l) }
	side.granted = func() []string {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.allowed
	}
	side.serve = func(_ context.Context, from string, q remote.Request) remote.Reply {
		if q.Op == "big" {
			return remote.Reply{Result: json.RawMessage(`"` + strings.Repeat("x", remote.MaxReply-100) + `"`)}
		}
		b, _ := json.Marshal(from)
		return remote.Reply{Result: b}
	}
	m.stop()
	m.remote = &side
	m.start()
	return r
}

func (r *remoteTest) allow(computers ...string) {
	r.mu.Lock()
	r.allowed = computers
	r.mu.Unlock()
	r.changed <- struct{}{}
}

func (r *remoteTest) call(computer, op string) (remote.Reply, error) {
	return (*r.link.Load()).Call(context.Background(), computer, remote.Request{Op: op})
}

func TestTwoDaemonsControlEachOtherAlthoughOneOnlyDialsOut(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("starts daemons")
	}
	a, b := newMachine(t, "alpha"), newOutbound(t, "beta")
	room := call[localapi.Room](a, "room/create", localapi.RoomReq{Room: "team"}).ID
	ann := a.agent("ann")
	join(t, a, b, room, localapi.InviteReq{}, false)
	bea := b.agent("bea")
	ra, rb := withRemote(a), withRemote(b)

	answered := func(from *remoteTest, self, to string) func() bool {
		return func() bool {
			r, err := from.call(to, "who")
			if err != nil && !errors.Is(err, remote.ErrUnreachable) {
				t.Fatalf("call: %v", err)
			}
			return err == nil && string(r.Result) == `"`+self+`"`
		}
	}
	// To the one that listens, by dialling it.
	surfacetest.Eventually(t, 10*time.Second, "an answer of the listening computer", answered(rb, b.node, a.node))
	// To the one that only dials out, once it allows it.
	if _, err := ra.call(b.node, "who"); !errors.Is(err, remote.ErrUnreachable) {
		t.Fatalf("without a permission: %v", err)
	}
	rb.allow(a.node)
	surfacetest.Eventually(t, 10*time.Second, "an answer over the link", answered(ra, a.node, b.node))

	// Messages pass while the link is busy.
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for ctx.Err() == nil {
				if _, err := ra.call(b.node, "big"); err != nil {
					time.Sleep(50 * time.Millisecond)
				}
			}
		})
	}
	for _, s := range []struct {
		from, to *machine
		as, in   string
	}{{a, b, ann, bea}, {b, a, bea, ann}} {
		msg := call[localapi.SendResp](s.from, "send", localapi.SendReq{Agent: s.as, Room: room, Text: "meanwhile"}).Message
		surfacetest.Eventually(t, 10*time.Second, "a message during remote control", func() bool {
			h := call[localapi.Entries](s.to, "history", localapi.HistoryReq{Room: room, Agent: s.in})
			for _, e := range h.Entries {
				if e.ID == msg {
					return true
				}
			}
			return false
		})
	}
	cancel()
	wg.Wait()

	a.stop()
	a.start()
	surfacetest.Eventually(t, 20*time.Second, "an answer after a restart of the caller", answered(ra, a.node, b.node))
	b.stop()
	b.start()
	surfacetest.Eventually(t, 20*time.Second, "an answer after a restart of the controlled computer", answered(ra, a.node, b.node))
	rb.allow()
	surfacetest.Eventually(t, 10*time.Second, "the end of the link", func() bool {
		_, err := ra.call(b.node, "who")
		return errors.Is(err, remote.ErrUnreachable)
	})
	b.setNet(node.NetworkOff)
	if _, err := rb.call(a.node, "who"); !errors.Is(err, remote.ErrUnreachable) {
		t.Fatalf("with networking off: %v", err)
	}
}

// The whole way: a permission given at a terminal lets the other computer see
// and write here over the link, and its end closes both.
func TestAnotherComputerSeesAndWritesUnderAPermissionUntilItIsStopped(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("starts daemons")
	}
	a, b := newMachine(t, "alpha"), newOutbound(t, "beta")
	room := call[localapi.Room](a, "room/create", localapi.RoomReq{Room: "team"}).ID
	a.agent("ann")
	join(t, a, b, room, localapi.InviteReq{}, false)
	bea := b.agent("bea")
	ra := withRemote(a) // alpha asks; beta has the real permissions
	ask := func(op, key string, args any) (r remote.Reply, err error) {
		raw, _ := json.Marshal(args)
		return (*ra.link.Load()).Call(t.Context(), b.node, remote.Request{Op: op, Key: key, Args: raw})
	}
	if _, err := ask("status", "", struct{}{}); !errors.Is(err, remote.ErrUnreachable) {
		t.Fatalf("without a permission: %v", err)
	}
	terms := localapi.AllowRemoteReq{Computer: a.node, May: []string{"see", "write"}}
	offer := call[localapi.AllowOfferResp](b, "allow/remote/offer", terms)
	terms.Expires, terms.Text = offer.Expires, offer.Text
	given := call[localapi.Permission](b, "allow/remote", terms)

	var st localapi.RemoteStatus
	surfacetest.Eventually(t, 15*time.Second, "the state of the other computer", func() bool {
		r, err := ask("status", "", struct{}{})
		return err == nil && r.Code == "" && json.Unmarshal(r.Result, &st) == nil && st.Node == b.node && st.Name == "beta"
	})
	send := map[string]any{"room": st.Local, "text": "from elsewhere", "to": []string{bea}}
	for range 2 { // the second is a repeat after a lost answer
		if r, err := ask("send", "k1", send); err != nil || r.Code != "" {
			t.Fatalf("send: %+v %v", r, err)
		}
	}
	got := 0
	for _, e := range call[localapi.InboxResp](b, "inbox", localapi.InboxReq{Agent: bea}).Entries {
		if e.Text == "from elsewhere" && e.From == st.Human {
			got++
		}
	}
	if got != 1 {
		t.Fatalf("the agent there has the message %d times", got)
	}
	log := call[localapi.RemoteLogResp](b, "remote/log", localapi.Empty{})
	if !slices.ContainsFunc(log.Lines, func(l localapi.RemoteLogLine) bool {
		return l.Op == "send" && l.ID == a.node && l.Result == remote.ResultOK
	}) {
		t.Fatalf("log %+v", log)
	}
	call[localapi.PermissionsResp](b, "allow/stop", localapi.IDReq{ID: given.ID})
	if r, err := ask("status", "", struct{}{}); err == nil && r.Code != remote.CodeNotAllowed {
		t.Fatalf("right after the stop: %+v", r)
	}
	surfacetest.Eventually(t, 10*time.Second, "the end of the link", func() bool {
		_, err := ask("status", "", struct{}{})
		return errors.Is(err, remote.ErrUnreachable)
	})
}

// The page of one daemon shows and writes at the other, through its own route.
func TestThePageUsesAnotherComputerThroughItsOwnDaemon(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("starts daemons")
	}
	a, b := newMachine(t, "alpha"), newOutbound(t, "beta")
	room := call[localapi.Room](a, "room/create", localapi.RoomReq{Room: "team"}).ID
	a.agent("ann")
	join(t, a, b, room, localapi.InviteReq{}, false)
	bea := b.agent("bea")
	other := func() localapi.Computer {
		var l localapi.ComputersResp
		if c := a.ui("GET", "/api/remote?again=1", nil, &l); c != 200 || len(l.Computers) != 1 || l.Computers[0].ID != b.node {
			t.Fatalf("list: %d %+v", c, l)
		}
		return l.Computers[0]
	}
	if o := other(); o.State == remote.StateReady || o.Name != "beta" {
		t.Fatalf("without a permission: %+v", o)
	}
	terms := localapi.AllowRemoteReq{Computer: a.node, May: []string{"see", "write"}}
	offer := call[localapi.AllowOfferResp](b, "allow/remote/offer", terms)
	terms.Expires, terms.Text = offer.Expires, offer.Text
	given := call[localapi.Permission](b, "allow/remote", terms)
	surfacetest.Eventually(t, 20*time.Second, "the page to find the computer", func() bool { return other().State == remote.StateReady })

	path := "/api/remote/" + b.node + "/"
	var st localapi.RemoteStatus
	if c := a.ui("GET", path+"status", nil, &st); c != 200 || st.Node != b.node {
		t.Fatalf("status: %d %+v", c, st)
	}
	for range 2 { // a second click
		body := map[string]any{"room": st.Local, "text": "from the page", "to": []string{bea}, "key": "draft"}
		if c := a.ui("POST", path+"send", body, nil); c != 200 {
			t.Fatalf("send: %d", c)
		}
	}
	var h localapi.Entries
	if c := a.ui("GET", path+"history?limit=10&room="+st.Local, nil, &h); c != 200 || len(h.Entries) != 1 || h.Entries[0].From != st.Human {
		t.Fatalf("history: %d %+v", c, h)
	}
	call[localapi.PermissionsResp](b, "allow/stop", localapi.IDReq{ID: given.ID})
	if c := a.ui("GET", path+"history?limit=10&room="+st.Local, nil, nil); c < 400 {
		t.Fatalf("after the stop: %d", c)
	}
	if o := other(); o.State == remote.StateReady {
		t.Fatalf("after the stop: %+v", o)
	}
}
