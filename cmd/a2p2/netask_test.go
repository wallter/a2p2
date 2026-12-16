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
)

// wholeDaemon runs the daemon itself in a home of its own, for commands that
// change its networking. It listens for others on loopback only, whatever
// address was decided.
func wholeDaemon(t *testing.T) *daemonForCLI {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	// Keep the advertised port reserved across startup. Otherwise even
	// this daemon's own UI can take it before the first net on.
	t.Cleanup(func() { ln.Close() })
	var claimed atomic.Bool
	return wholeDaemonListening(t, addr, func(string) (net.Listener, error) {
		if !claimed.Swap(true) {
			return ln, nil
		}
		return net.Listen("tcp", addr) // a later off/on reopens the port
	})
}

// wholeDaemonListening is wholeDaemon advertising addr and listening with
// listen.
func wholeDaemonListening(t *testing.T, addr string, listen func(string) (net.Listener, error)) *daemonForCLI {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(dir, "h")
	if err := errors.Join(os.Mkdir(home, 0o700), os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"ui":"127.0.0.1:0","advertise":["`+addr+`"]}`), 0o600)); err != nil {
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

// One command on a new computer: invite asks once for the networking, makes
// the room and prints the invite; the second invite asks and makes nothing.
func TestInviteTurnsNetworkingOnAndMakesTheRoom(t *testing.T) {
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

// An agent's shell makes the room too, once networking is on (D109: the
// permission it looks for first knows no such room).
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

// Networking is a person's decision: without the yes, or without a person,
// invite and join change nothing and leave no room behind.
func TestInviteAndJoinNeedThePersonForNetworking(t *testing.T) {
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

// A machine that only connects out cannot invite; nothing is asked and no
// room is made that nobody could join.
func TestInviteOnAnOutboundOnlyMachineMakesNoRoom(t *testing.T) {
	d := outboundDaemon(t)
	_, serr, err := d.run(t, true, "yes\n", "invite", "design")
	if err == nil || strings.Contains(serr, "Type yes") || d.hasRoom(t, "design") {
		t.Fatalf("stderr %q, err %v", serr, err)
	}
}

// An id that is not here is a mistake, never the name of a new room.
func TestInviteToAnUnknownIDMakesNoRoom(t *testing.T) {
	d := wholeDaemon(t)
	if _, _, err := d.run(t, true, "yes\n", "invite", "r_0123456789abcdef0123456789abcdef"); err == nil {
		t.Fatal("invited to a room that is not here")
	}
	if d.hasRoom(t, "r_0123456789abcdef0123456789abcdef") {
		t.Fatal("made a room out of an id")
	}
}

// someInvite is a well-formed invite of a machine that does not exist.
func someInvite(t *testing.T) string {
	t.Helper()
	tok, err := core.EncodeToken(core.Token{Addrs: []string{"127.0.0.1:1"}})
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// Two new computers connect with invite, join and confirm. On the joining
// one the yes for networking and the yes for the invite are separate.
func TestTwoNewComputersConnect(t *testing.T) {
	a, b := wholeDaemon(t), wholeDaemon(t)
	out, serr, err := a.run(t, true, "yes\n", "invite", "design")
	if err != nil {
		t.Fatalf("invite: %q %v", serr, err)
	}
	token := strings.TrimSpace(out)
	if _, serr, err := b.run(t, true, "yes\n", "join", token); err == nil || !strings.Contains(serr, "Join on these terms?") {
		t.Fatalf("one yes joined: %q %v", serr, err)
	}
	if b.network(t) != node.NetworkOn || b.hasRoom(t, "design") {
		t.Fatal("after the first yes: networking is off, or the room is here")
	}
	if _, serr, err := b.run(t, true, "yes\n", "join", token, "--no-wait"); err != nil || strings.Contains(serr, "Turn networking on?") {
		t.Fatalf("join: %q %v", serr, err)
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
}

// A paste that is not an invite is refused before anything is asked.
func TestJoinRefusesABadInviteBeforeNetworking(t *testing.T) {
	d := wholeDaemon(t)
	_, serr, err := d.run(t, true, "yes\nyes\n", "join", "K7M2QX")
	if err == nil || strings.Contains(serr, "Type yes") || d.network(t) != node.NetworkOff {
		t.Fatalf("stderr %q, err %v, network %s", serr, err, d.network(t))
	}
}

// When this machine cannot listen, nobody could join: no room is made.
func TestInviteMakesNoRoomWhenThePortIsTaken(t *testing.T) {
	d := wholeDaemonListening(t, "127.0.0.1:1", func(string) (net.Listener, error) { return nil, errors.New("address already in use") })
	if out, _, err := d.run(t, true, "yes\n", "invite", "design"); err == nil || out != "" {
		t.Fatalf("out %q, err %v", out, err)
	}
	if d.hasRoom(t, "design") {
		t.Fatal("a room was made that nobody can join")
	}
}

// Invites asked for at the same moment make one room.
func TestInvitesAtTheSameTimeMakeOneRoom(t *testing.T) {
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

// An unset variable in a launcher must not start the full tool server.
func TestAnEmptyLeadIsRefused(t *testing.T) {
	t.Setenv("A2P2_HOME", t.TempDir())
	if err := run(t.Context(), "mcp", []string{"--lead", ""}); err == nil || !strings.Contains(err.Error(), "--lead is empty") {
		t.Fatalf("got %v", err)
	}
}
