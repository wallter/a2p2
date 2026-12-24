package peer

import (
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

type joinH struct {
	countH
	js     *node.JoinServer
	bodies atomic.Int64
	from   atomic.Value
}

func (h *joinH) Handle(ctx context.Context, key *core.PublicKey, source string, body []byte) wire.JoinReply {
	h.bodies.Add(1)
	if key != nil {
		h.from.Store(key.NodeID())
	}
	return h.js.Handle(ctx, key, source, body)
}

func machine(t *testing.T, id *Identity) *node.Rooms {
	t.Helper()
	st, err := store.OpenTest(filepath.Join(t.TempDir(), "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	r, err := node.OpenRooms(bg, node.NewMachine(st, id.Key, node.MachineOpts{}))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func noSleep(ctx context.Context, _ time.Duration) error { return ctx.Err() }

func TestJoinOverTLSBetweenTwoMachines(t *testing.T) {
	t.Parallel()
	ida, idb := newID(t), newID(t)
	a, b := machine(t, ida), machine(t, idb)
	h := &joinH{js: node.NewJoinServer(a)}
	addr := serve(t, ida, h, nil)
	room, err := a.CreateRoom(bg, "team")
	if err != nil {
		t.Fatal(err)
	}
	inv, err := a.Invite(bg, room, node.RoleAdmin, true, []string{addr})
	if err != nil {
		t.Fatal(err)
	}
	j := node.NewJoiner(b, NewJoinClient(idb), node.JoinerOpts{Name: "bee", Sleep: noSleep})
	p, err := j.JoinPreview(bg, inv.Token)
	if err != nil || p.Room != room || p.Admin != ida.NodeID() || p.Role != node.RoleAdmin || !p.History {
		t.Fatalf("preview: %+v %v", p, err)
	}
	if o, err := j.JoinAccept(bg, inv.Token, p.ID, 0); err != nil || o.State != wire.JoinStateAccepted {
		t.Fatalf("accept: %+v %v", o, err)
	}
	qs, err := a.Requests(bg)
	if err != nil || len(qs) != 1 || qs[0].Node != idb.NodeID() {
		t.Fatalf("requests: %+v %v", qs, err)
	}
	if c, err := a.Confirm(bg, qs[0].ID, true, node.ConfirmOpts{}); err != nil || c.State != store.RequestApproved {
		t.Fatalf("confirm: %+v %v", c, err)
	}
	os, err := j.Resume(bg, time.Minute)
	if err != nil || len(os) != 1 || os[0].State != wire.JoinStateSigned {
		t.Fatalf("resume: %+v %v", os, err)
	}
	sa, _ := a.State(room)
	sb, err := b.State(room)
	if err != nil || !slices.Equal(sa.Members, sb.Members) || !slices.Equal(sa.Admins, sb.Admins) || len(sb.Admins) != 2 {
		t.Fatalf("states: %+v %+v %v", sa, sb, err)
	}
	if h.from.Load() != idb.NodeID() || h.calls.Load() != 0 {
		t.Fatalf("server saw %v; pull calls %d", h.from.Load(), h.calls.Load())
	}
}

func TestJoinOverTLSToTheWrongKeySendsNothing(t *testing.T) {
	t.Parallel()
	ida, idb, idm := newID(t), newID(t), newID(t)
	a, b := machine(t, ida), machine(t, idb)
	h := &joinH{js: node.NewJoinServer(machine(t, idm))}
	addr := serve(t, idm, h, nil)
	room, err := a.CreateRoom(bg, "team")
	if err != nil {
		t.Fatal(err)
	}
	inv, err := a.Invite(bg, room, "", false, []string{addr})
	if err != nil {
		t.Fatal(err)
	}
	j := node.NewJoiner(b, NewJoinClient(idb), node.JoinerOpts{Name: "bee", Sleep: noSleep})
	if _, err := j.JoinPreview(bg, inv.Token); !errors.Is(err, node.ErrWrongKey) {
		t.Fatalf("got %v, want wrong_key", err)
	}
	if h.bodies.Load() != 0 || h.calls.Load() != 0 {
		t.Fatalf("the server was given %d bodies", h.bodies.Load())
	}
}

func TestJoinRouteRefusesOversizeBodies(t *testing.T) {
	t.Parallel()
	id := newID(t)
	h := &joinH{js: node.NewJoinServer(machine(t, id))}
	addr := serve(t, id, h, nil)
	c := keyClient(t, newID(t))
	big := `{"secret":"` + strings.Repeat("a", int(maxJoinV2Body)) + `"}`
	if code, err := post(c, addr, pathJoinV3, big); err != nil || code != 413 {
		t.Fatalf("oversize join: %d %v", code, err)
	}
	if code, err := post(c, addr, pathJoinV3, `{"v":3,"op":"open"}`); err != nil || code != 400 {
		t.Fatalf("bad join: %d %v", code, err)
	}
	if h.bodies.Load() != 1 {
		t.Fatalf("bodies handed over: %d", h.bodies.Load())
	}
}

func TestJoinRouteLimitsEachSourceAddressBeforeReadingTheBody(t *testing.T) {
	t.Parallel()
	id := newID(t)
	h := &joinH{js: node.NewJoinServer(machine(t, id))}
	addr := serve(t, id, h, nil)
	for i := 0; i <= wire.OpensPerMinute; i++ {
		c := keyClient(t, newID(t))
		code, err := post(c, addr, pathJoinV3, `{"v":3,"op":"open"}`)
		want := 400
		if i == wire.OpensPerMinute {
			want = 429
		}
		if err != nil || code != want {
			t.Fatalf("request %d: %d %v", i, code, err)
		}
	}
	if n := h.bodies.Load(); n != int64(wire.OpensPerMinute) {
		t.Fatalf("bodies handed over: %d", n)
	}
}

func TestLimiterRefusesNewKeysRatherThanEvictingLiveOnes(t *testing.T) {
	t.Parallel()
	l := newLimiter()
	now := time.Now()
	l.now = func() time.Time { return now }
	live := "live"
	for i := 0; i < 5; i++ {
		l.allow(live)
	}
	for i := 0; i < 3*rateMaxKeys; i++ {
		l.allow(string(rune(i + 1000)))
	}
	if len(l.m) > rateMaxKeys {
		t.Fatalf("limiter holds %d keys", len(l.m))
	}
	if b := l.m[live]; b == nil || b.tokens > rateBurst-5+0.01 {
		t.Fatalf("the live key lost its bucket: %+v", b)
	}
	if l.allow("newest") {
		t.Fatal("a new key was let in while the table is full of live keys")
	}
}

func TestJoinRouteRefusedRequestsReachNoHandler(t *testing.T) {
	saved := joinReads
	joinReads = 3
	t.Cleanup(func() { joinReads = saved })
	id := newID(t)
	h := &joinH{js: node.NewJoinServer(machine(t, id))}
	addr := serve(t, id, h, nil)
	c := keyClient(t, newID(t))
	big := `{"v":3,"op":"open","name":"` + strings.Repeat("a", int(maxJoinV2Body)) + `"}`
	if code, err := post(c, addr, pathJoinV3, big); err != nil || code != 413 {
		t.Fatalf("oversized: %d %v", code, err)
	}
	unknown := `{"v":3,"op":"open","invite":"` + strings.Repeat("1", 96) + `","proof":"` + strings.Repeat("2", 96) + `","name":"z"}`
	if code, err := post(c, addr, pathJoinV3, unknown); err != nil || code != 403 {
		t.Fatalf("unknown invite: %d %v", code, err)
	}
	if code, err := post(c, addr, pathJoinV3, unknown); err != nil || code != 403 {
		t.Fatalf("unknown invite again: %d %v", code, err)
	}
	if code, err := post(c, addr, pathJoinV3, unknown); err != nil || code != 429 {
		t.Fatalf("past the source's budget: %d %v", code, err)
	}
	if n := h.bodies.Load(); n != 2 {
		t.Fatalf("bodies handed to the join server: %d, want the 2 unknown invites", n)
	}
}

func silentListener(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var closed bool
	var conns []net.Conn
	t.Cleanup(func() {
		ln.Close()
		mu.Lock()
		closed = true
		for _, c := range conns {
			c.Close()
		}
		conns = nil
		mu.Unlock()
	})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			if closed {
				mu.Unlock()
				c.Close()
				continue
			}
			conns = append(conns, c)
			mu.Unlock()
		}
	}()
	return ln.Addr().String()
}

func TestJoinRacesPastSevenSilentAddressesUnderFiveSeconds(t *testing.T) {
	t.Parallel()
	ida, idb := newID(t), newID(t)
	a, b := machine(t, ida), machine(t, idb)
	h := &joinH{js: node.NewJoinServer(a)}
	adminAddr := serve(t, ida, h, nil)
	addrs := make([]string, 0, 8)
	for range 7 {
		addrs = append(addrs, silentListener(t))
	}
	addrs = append(addrs, adminAddr)

	room, err := a.CreateRoom(bg, "team")
	if err != nil {
		t.Fatal(err)
	}
	inv, err := a.Invite(bg, room, node.RoleMember, false, addrs)
	if err != nil {
		t.Fatal(err)
	}
	j := node.NewJoiner(b, NewJoinClient(idb), node.JoinerOpts{Name: "bee", Sleep: noSleep})
	start := time.Now()
	p, err := j.JoinPreview(bg, inv.Token)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("preview failed after %v: %v", elapsed, err)
	}
	if p.Room != room || p.Admin != ida.NodeID() {
		t.Fatalf("preview = %+v", p)
	}
	if elapsed >= 5*time.Second {
		t.Fatalf("preview took %v, want under 5s", elapsed)
	}

	// Second call on the same JoinClient remembers the winning address and skips the 7 silent ones.
	start2 := time.Now()
	if o, err := j.JoinAccept(bg, inv.Token, p.ID, 0); err != nil || o.State != wire.JoinStateAccepted {
		t.Fatalf("accept = %+v, err = %v", o, err)
	}
	if d := time.Since(start2); d >= time.Second {
		t.Fatalf("second call (accept) took %v; expected remembered winner to dial first (<1s)", d)
	}
}

func TestJoinSkipsWrongKeyListenerAndSendsItNoBody(t *testing.T) {
	t.Parallel()
	ida, idb, idm := newID(t), newID(t), newID(t)
	a, b := machine(t, ida), machine(t, idb)
	wrongH := &joinH{js: node.NewJoinServer(machine(t, idm))}
	wrongAddr := serve(t, idm, wrongH, nil)
	adminH := &joinH{js: node.NewJoinServer(a)}
	adminAddr := serve(t, ida, adminH, nil)

	room, err := a.CreateRoom(bg, "team")
	if err != nil {
		t.Fatal(err)
	}
	inv, err := a.Invite(bg, room, node.RoleMember, false, []string{wrongAddr, adminAddr})
	if err != nil {
		t.Fatal(err)
	}
	j := node.NewJoiner(b, NewJoinClient(idb), node.JoinerOpts{Name: "bee", Sleep: noSleep})
	p, err := j.JoinPreview(bg, inv.Token)
	if err != nil || p.Room != room || p.Admin != ida.NodeID() {
		t.Fatalf("preview = %+v, err = %v", p, err)
	}
	if wrongH.bodies.Load() != 0 || wrongH.calls.Load() != 0 {
		t.Fatalf("wrong-key listener received %d bodies, %d calls", wrongH.bodies.Load(), wrongH.calls.Load())
	}
	if adminH.bodies.Load() != 1 {
		t.Fatalf("admin listener received %d bodies, want 1", adminH.bodies.Load())
	}
}

func gatedForwardListener(t *testing.T, target string, arrived *atomic.Int32, release <-chan struct{}) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer in.Close()
				arrived.Add(1)
				<-release
				out, err := net.DialTimeout("tcp", target, 2*time.Second)
				if err != nil {
					return
				}
				defer out.Close()
				go func() {
					_, _ = io.Copy(out, in)
					_ = out.Close()
				}()
				_, _ = io.Copy(in, out)
			}()
		}
	}()
	return ln.Addr().String()
}

func TestJoinWithEightAddressesOfOneMachineSucceeds(t *testing.T) {
	t.Parallel()
	ida, idb := newID(t), newID(t)
	a, b := machine(t, ida), machine(t, idb)
	h := &joinH{js: node.NewJoinServer(a)}
	adminAddr := serve(t, ida, h, nil)

	// Eight distinct addresses all forwarding to the single admin listener.
	// Hold forwarding until all 8 dials have arrived, then release them simultaneously
	// so all 8 race concurrently into the same listener and concurrent fingerprintCheck.
	var arrived atomic.Int32
	release := make(chan struct{})
	addrs := make([]string, 0, 8)
	for range 8 {
		addrs = append(addrs, gatedForwardListener(t, adminAddr, &arrived, release))
	}
	go func() {
		deadline := time.Now().Add(4 * time.Second)
		for arrived.Load() < 8 && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		close(release)
	}()

	room, err := a.CreateRoom(bg, "team")
	if err != nil {
		t.Fatal(err)
	}
	inv, err := a.Invite(bg, room, node.RoleMember, false, addrs)
	if err != nil {
		t.Fatal(err)
	}
	j := node.NewJoiner(b, NewJoinClient(idb), node.JoinerOpts{Name: "bee", Sleep: noSleep})
	p, err := j.JoinPreview(bg, inv.Token)
	if err != nil || p.Room != room || p.Admin != ida.NodeID() {
		t.Fatalf("preview = %+v, err = %v", p, err)
	}
	if got := arrived.Load(); got < 8 {
		t.Fatalf("expected all 8 addresses to race concurrently, only %d arrived", got)
	}
	if o, err := j.JoinAccept(bg, inv.Token, p.ID, 0); err != nil || o.State != wire.JoinStateAccepted {
		t.Fatalf("accept = %+v, err = %v", o, err)
	}
	qs, err := a.Requests(bg)
	if err != nil || len(qs) != 1 {
		t.Fatalf("requests = %+v, err = %v", qs, err)
	}
	if c, err := a.Confirm(bg, qs[0].ID, true, node.ConfirmOpts{}); err != nil || c.State != store.RequestApproved {
		t.Fatalf("confirm = %+v, err = %v", c, err)
	}
	os, err := j.Resume(bg, time.Minute)
	if err != nil || len(os) != 1 || os[0].State != wire.JoinStateSigned {
		t.Fatalf("resume = %+v, err = %v", os, err)
	}

	// Already-cancelled context must return context.Canceled, not "no usable address".
	canceled, cancel := context.WithCancel(bg)
	cancel()
	if _, err := j.JoinPreview(canceled, inv.Token); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled preview err = %v, want context.Canceled", err)
	}
}
