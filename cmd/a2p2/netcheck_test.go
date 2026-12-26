package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/peer"
	"github.com/wallter/a2p2/internal/wire"
)

type refuseAll struct{ peer.Handler } // a call of a route it lacks panics

func (refuseAll) SharesRoom(string) bool { return true }

func (refuseAll) Inbound(string, string) {}

func (refuseAll) Control() *peer.Control { return nil }

func (refuseAll) Handle(context.Context, *core.PublicKey, string, []byte) wire.JoinReply {
	return wire.JoinReply{}
}

func (refuseAll) Serve(context.Context, string, *wire.PullRequest) (*wire.PullResponse, error) {
	return nil, errors.New("not served")
}

func cli(t *testing.T, args ...string) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()
	err = run(context.Background(), args[0], args[1:])
	os.Stdout = old
	w.Close()
	return <-done, err
}

func TestNetCheckOfAnInviteOrAnAddressGoesThroughTheCommandsOwnParsing(t *testing.T) {
	t.Setenv("A2P2_HOME", t.TempDir())
	id, err := peer.LoadIdentity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	other, err := peer.LoadIdentity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- peer.Serve(ctx, ln, id, refuseAll{}) }()
	defer func() { cancel(); <-served }()
	addr := ln.Addr().String()
	token := func(key *peer.Identity) string {
		fp, ok := core.KeyFingerprint(key.NodeID())
		if !ok {
			t.Fatal("fingerprint")
		}
		s, err := core.EncodeToken(core.Token{Secret: [core.TokenSecretBytes]byte{1}, Fingerprint: fp, Addrs: []string{addr}})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	check := func(args ...string) addrCheckOut {
		t.Helper()
		out, err := cli(t, append([]string{"net", "check", "--json"}, args...)...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		var got addrCheckOut
		if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Addrs) != 1 {
			t.Fatalf("%v: %q %v", args, out, err)
		}
		return got
	}
	if got := check("--invite", token(id)); !got.Invite || got.Addrs[0].Result != wire.ProbeReached || got.Addrs[0].Node != id.NodeID() {
		t.Fatalf("the invite's key: %+v", got)
	}
	if got := check("--invite", token(other)); got.Addrs[0].Result != wire.ProbeWrongKey {
		t.Fatalf("another key: %+v", got)
	}
	if got := check(addr); got.Addrs[0].Result != wire.ProbeReached || got.Addrs[0].Node != id.NodeID() {
		t.Fatalf("HOST:PORT: %+v", got)
	}
	if _, err := cli(t, "net", "check", "--invite", "a2p2-not-a-token"); err == nil || !strings.Contains(err.Error(), "token") {
		t.Fatalf("a bad token: %v", err)
	}
}

func TestNetCheckOfAnAddressExitsOneWhenItDidNotAnswerAsAnA2P2Machine(t *testing.T) {
	t.Setenv("A2P2_HOME", t.TempDir())
	id, err := peer.LoadIdentity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := ln.Addr().String()
	ln.Close()
	srv, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- peer.Serve(ctx, srv, id, refuseAll{}) }()
	defer func() { cancel(); <-served }()
	if out, err := cli(t, "net", "check", dead); err == nil || !strings.Contains(err.Error(), "did not answer as an a2p2 machine") || !strings.Contains(out, "refused") {
		t.Fatalf("a refused address: out %q, err %v", out, err)
	}
	if out, err := cli(t, "net", "check", srv.Addr().String()); err != nil || !strings.Contains(out, "an a2p2 machine answered") {
		t.Fatalf("a reached address: out %q, err %v", out, err)
	}
}

func TestPersonHelpKeepsTerminalRule(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"-h"}, {"on", "-h"}, {"off", "-h"}} {
		c := newCmd(t.Context(), "net")
		if err := netCmd(c, args); !errors.Is(err, errUsage) || !c.help {
			t.Fatalf("net %v: expected help, got %v", args, err)
		}
		got := c.helpText.String()
		if !strings.Contains(got, "on and off are decided at a terminal; net check needs none") || strings.Contains(got, "--person") {
			t.Errorf("net %v: %s", args, got)
		}
	}
}

func TestNetCheckDoesNotDoubleNotListeningAndListsCutAddresses(t *testing.T) {
	t.Parallel()
	var buf strings.Builder
	printNetCheck(&buf, node.NetCheck{
		State:         node.NetworkOn,
		Listening:     false,
		Listen:        "0.0.0.0:7423",
		Fault:         "not listening: bind: address already in use",
		Reach:         node.Reach{State: node.ReachNo, Why: "not listening: bind: address already in use"},
		NotAdvertised: []string{"172.18.5.1:7423 (past the 8-address limit)"},
	})
	got := buf.String()
	if strings.Contains(got, "not listening: not listening:") {
		t.Fatalf("doubled 'not listening' in output:\n%s", got)
	}
	if !strings.Contains(got, "network    on, but not listening: bind: address already in use") {
		t.Fatalf("missing expected network line in output:\n%s", got)
	}
	if !strings.Contains(got, "not advertised: 172.18.5.1:7423 (past the 8-address limit)") {
		t.Fatalf("missing cut address in output:\n%s", got)
	}
}

func TestNetCheckJSONWritesAngleBracketsAndAmpersandsAsWritten(t *testing.T) {
	t.Setenv("A2P2_HOME", t.TempDir())

	const arg = "a<b>&c:99999999"
	out, err := cli(t, "net", "check", "--json", arg)

	if err == nil || !strings.Contains(err.Error(), "did not answer as an a2p2 machine") {
		t.Fatalf("net check --json: %v", err)
	}
	for _, esc := range []string{`\u003c`, `\u003e`, `\u0026`} {
		if strings.Contains(out, esc) {
			t.Fatalf("--json HTML-escaped the address as %s: %q", esc, out)
		}
	}
	if !strings.Contains(out, arg) {
		t.Fatalf("--json does not write the address as it is: %q", out)
	}
}
