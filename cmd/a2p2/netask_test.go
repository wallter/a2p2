package main

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// wholeDaemon runs the daemon itself in a home of its own, for commands that
// change its networking. It listens for others on loopback only, whatever
// address was decided.
func wholeDaemon(t *testing.T) *daemonForCLI {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(dir, "h")
	if err := errors.Join(os.Mkdir(home, 0o700), os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"ui":"127.0.0.1:0"}`), 0o600)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("A2P2_HOME", home)
	ctx, cancel := context.WithCancel(context.Background())
	ready, ended := make(chan struct{}), make(chan error, 1)
	go func() {
		ended <- daemon.RunWith(ctx, home, "test", daemon.RunOpts{
			Ready:  func() { close(ready) },
			Listen: func(string) (net.Listener, error) { return net.Listen("tcp", "127.0.0.1:0") },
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
	return &daemonForCLI{cl: daemon.Client(home)}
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

// Networking is a person's decision: without the yes, or without a person,
// invite and join change nothing and leave no room behind.
func TestInviteAndJoinNeedThePersonForNetworking(t *testing.T) {
	d := wholeDaemon(t)
	for _, args := range [][]string{{"invite", "design"}, {"join", "a2p2:x"}} {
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
