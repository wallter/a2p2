package main

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func wholeDaemon(t *testing.T) *daemonForCLI {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()

	t.Cleanup(func() { ln.Close() })
	var claimed atomic.Bool
	return wholeDaemonListening(t, addr, func(string) (net.Listener, error) {
		if !claimed.Swap(true) {
			return ln, nil
		}
		return net.Listen("tcp", addr)
	})
}

// keys is more for config.json, each with a comma after it.
func wholeDaemonListening(t *testing.T, addr string, listen func(string) (net.Listener, error), keys ...string) *daemonForCLI {
	t.Helper()
	dir, err := os.MkdirTemp(surfacetest.SockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(dir, "h")
	if err := errors.Join(os.Mkdir(home, 0o700), os.WriteFile(filepath.Join(home, "config.json"), []byte(`{`+strings.Join(keys, "")+`"ui":"127.0.0.1:0","advertise":["`+addr+`"]}`), 0o600)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ready, ended := make(chan struct{}), make(chan error, 1)
	go func() {
		ended <- daemon.RunWith(ctx, home, "test", daemon.RunOpts{
			Ready:  func() { close(ready) },
			Listen: listen,
		})
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-ended; err != nil {
			t.Error(err)
		}
		os.RemoveAll(dir)
	})
	select {
	case <-ready:
	case err := <-ended:
		ended <- nil
		t.Fatal(err)
	}
	return &daemonForCLI{cl: daemon.Client(home), home: home}
}

func (d *daemonForCLI) network(t *testing.T) string {
	t.Helper()
	var st localapi.Status
	if err := d.cl.Call(t.Context(), "status", localapi.StatusReq{}, &st); err != nil {
		t.Fatal(err)
	}
	return st.Network.State
}

func (d *daemonForCLI) hasRoom(t *testing.T, label string) bool {
	t.Helper()
	var res localapi.RoomsResp
	if err := d.cl.Call(t.Context(), "room/list", localapi.RoomListReq{}, &res); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range res.Rooms {
		if r.Label == label {
			n++
		}
	}
	if n > 1 {
		t.Fatalf("%d rooms named %s", n, label)
	}
	return n == 1
}

func TestInviteTurnsNetworkingOnAndMakesTheRoom(t *testing.T) {
	t.Parallel()
	d := wholeDaemon(t)
	out, serr, err := d.run(t, true, "yes\n", "invite", "design")
	if err != nil || !strings.HasPrefix(out, "a2p2:") || strings.Count(strings.TrimSpace(out), "\n") != 0 {
		t.Fatalf("out %q, stderr %q, err %v", out, serr, err)
	}
	if d.network(t) != node.NetworkOn || !d.hasRoom(t, "design") {
		t.Fatal("networking or the room is missing")
	}
	for _, want := range []string{"Anyone who can reach this address can connect", "To undo: a2p2 net off", "it was made"} {
		if !strings.Contains(serr, want) {
			t.Errorf("stderr lacks %q: %q", want, serr)
		}
	}
	out, serr, err = d.run(t, true, "", "invite", "design")
	if err != nil || !strings.HasPrefix(out, "a2p2:") || strings.Contains(serr, "Type yes") || strings.Contains(serr, "it was made") {
		t.Fatalf("again: out %q, stderr %q, err %v", out, serr, err)
	}
	d.hasRoom(t, "design")
}

func TestInviteFromAnAgentsShellMakesTheRoom(t *testing.T) {
	d := wholeDaemon(t)
	if _, _, err := d.run(t, true, "yes\n", "net", "on", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	inShell(t, map[string]string{"AI_AGENT": "opencode"})
	out, serr, err := d.run(t, false, "", "invite", "design")
	if err != nil || !strings.HasPrefix(out, "a2p2:") || !strings.Contains(serr, "it was made") {
		t.Fatalf("out %q, stderr %q, err %v", out, serr, err)
	}
}

func TestInviteAndJoinNeedThePersonForNetworking(t *testing.T) {
	t.Parallel()
	d := wholeDaemon(t)
	for _, args := range [][]string{{"invite", "design"}, {"join", someInvite(t)}} {
		for _, at := range []bool{true, false} {
			out, _, err := d.run(t, at, "no\n", args[0], args[1:]...)
			if err == nil || out != "" {
				t.Fatalf("%v at a terminal %v: out %q, err %v", args, at, out, err)
			}
		}
	}
	if d.network(t) != node.NetworkOff || d.hasRoom(t, "design") {
		t.Fatal("something changed without a yes")
	}
}

func TestInviteOnAnOutboundOnlyMachineMakesNoRoom(t *testing.T) {
	d := outboundDaemon(t)
	_, serr, err := d.run(t, true, "yes\n", "invite", "design")
	if err == nil || strings.Contains(serr, "Type yes") || d.hasRoom(t, "design") {
		t.Fatalf("stderr %q, err %v", serr, err)
	}
}

func TestInviteToAnUnknownIDMakesNoRoom(t *testing.T) {
	t.Parallel()
	d := wholeDaemon(t)
	if _, _, err := d.run(t, true, "yes\n", "invite", "r_0123456789abcdef0123456789abcdef"); err == nil {
		t.Fatal("invited to a room that is not here")
	}
	if d.hasRoom(t, "r_0123456789abcdef0123456789abcdef") {
		t.Fatal("made a room out of an id")
	}
}

func someInvite(t *testing.T) string {
	t.Helper()
	tok, err := core.EncodeToken(core.Token{Addrs: []string{"127.0.0.1:1"}})
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// The joiner connects out only and opens no port; messages still go both ways.
func TestTwoNewComputersConnect(t *testing.T) {
	t.Parallel()
	a, b := wholeDaemon(t), wholeDaemon(t)
	out, serr, err := a.run(t, true, "yes\n", "invite", "design")
	if err != nil {
		t.Fatalf("invite: %q %v", serr, err)
	}
	token := strings.TrimSpace(out)
	if _, serr, err := b.run(t, true, "no\n", "join", token); err == nil || !strings.Contains(serr, "Join on these terms?") ||
		strings.Contains(serr, "Turn networking on?") || b.network(t) != node.NetworkOff {
		t.Fatalf("declined: %q %v, network %s", serr, err, b.network(t))
	}
	if _, serr, err := b.run(t, true, "yes\n", "join", token, "--no-wait"); err != nil ||
		!strings.Contains(serr, "To accept connections too: a2p2 net on") || b.network(t) != node.NetworkOutbound {
		t.Fatalf("join: %q %v, network %s", serr, err, b.network(t))
	}
	if b.hasRoom(t, "design") {
		t.Fatal("joined before the admin's person approved")
	}
	if _, serr, err := a.run(t, true, "yes\n", "confirm"); err != nil {
		t.Fatalf("confirm: %q %v", serr, err)
	}
	for deadline := time.Now().Add(netApplyWait); !b.hasRoom(t, "design"); time.Sleep(netApplyLook) {
		if time.Now().After(deadline) {
			t.Fatal("the room did not arrive after the approval")
		}
	}
	for _, way := range []struct {
		from, to *daemonForCLI
		text     string
	}{{a, b, "from the admin"}, {b, a, "from the joiner"}} {
		if _, serr, err := way.from.run(t, true, "", "send", "--room", "design", "@everyone "+way.text); err != nil {
			t.Fatalf("send: %q %v", serr, err)
		}
		for deadline := time.Now().Add(netApplyWait); ; time.Sleep(netApplyLook) {
			out, serr, err := way.to.run(t, true, "", "history", "--room", "design")
			if err == nil && strings.Contains(out, way.text) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%q did not arrive: %q %q %v", way.text, out, serr, err)
			}
		}
	}
}

func TestJoinRefusesABadInviteBeforeNetworking(t *testing.T) {
	t.Parallel()
	d := wholeDaemon(t)
	_, serr, err := d.run(t, true, "yes\nyes\n", "join", "K7M2QX")
	if err == nil || strings.Contains(serr, "Type yes") || d.network(t) != node.NetworkOff {
		t.Fatalf("stderr %q, err %v, network %s", serr, err, d.network(t))
	}
}

func TestInviteMakesNoRoomWhenThePortIsTaken(t *testing.T) {
	t.Parallel()
	d := wholeDaemonListening(t, "127.0.0.1:1", func(string) (net.Listener, error) { return nil, errors.New("address already in use") })
	if out, _, err := d.run(t, true, "yes\n", "invite", "design"); err == nil || out != "" {
		t.Fatalf("out %q, err %v", out, err)
	}
	if d.hasRoom(t, "design") {
		t.Fatal("a room was made that nobody can join")
	}
}

func TestInvitesAtTheSameTimeMakeOneRoom(t *testing.T) {
	t.Parallel()
	d := wholeDaemon(t)
	if _, serr, err := d.run(t, true, "yes\n", "invite", "first"); err != nil {
		t.Fatalf("%q %v", serr, err)
	}
	const callers = 8
	made, errs := make(chan bool, callers), make(chan error, callers)
	for range callers {
		go func() {
			var r localapi.InviteResp
			errs <- d.cl.Call(t.Context(), "room/invite", localapi.InviteReq{Room: "design", Make: true}, &r)
			made <- r.Made
		}()
	}
	n := 0
	for range callers {
		if err := <-errs; err != nil {
			t.Error(err)
		}
		if <-made {
			n++
		}
	}
	if n != 1 || !d.hasRoom(t, "design") {
		t.Fatalf("%d of %d invites made a room", n, callers)
	}
}

func TestAnEmptyLeadIsRefused(t *testing.T) {
	t.Setenv("A2P2_HOME", t.TempDir())
	if err := run(t.Context(), "mcp", []string{"--lead", ""}); err == nil || !strings.Contains(err.Error(), "--lead is empty") {
		t.Fatalf("got %v", err)
	}
}

// A join that cannot reach the admin says so and uses nothing up.
func TestAnUnreachableAdminLeavesTheInviteUsable(t *testing.T) {
	t.Parallel()
	a, b := wholeDaemon(t), wholeDaemon(t)
	out, serr, err := a.run(t, true, "yes\n", "invite", "design")
	if err != nil {
		t.Fatalf("invite: %q %v", serr, err)
	}
	token := strings.TrimSpace(out)
	if _, serr, err := a.run(t, true, "yes\n", "net", "off"); err != nil {
		t.Fatalf("net off: %q %v", serr, err)
	}
	_, _, err = b.run(t, true, "yes\n", "join", token, "--no-wait")
	if err == nil || !strings.Contains(err.Error(), "cannot reach the admin machine of this invite (127.0.0.1:") || !strings.Contains(err.Error(), "nothing blocks that TCP port") ||
		!strings.Contains(err.Error(), "The invite still works") || exitStatus(err) != 1 || b.network(t) != node.NetworkOff {
		t.Fatalf("unreachable: %v, network %s", err, b.network(t))
	}
	if _, serr, err := a.run(t, true, "yes\n", "net", "on", "127.0.0.1:0"); err != nil {
		t.Fatalf("net on: %q %v", serr, err)
	}
	if _, serr, err := b.run(t, true, "yes\n", "join", token, "--no-wait"); err != nil {
		t.Fatalf("the same invite: %q %v", serr, err)
	}
}
