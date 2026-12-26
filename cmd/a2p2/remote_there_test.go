package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestRemoteActsAsThePersonAndForNoAgent(t *testing.T) {
	d := newDaemonForCLI(t)
	commands := [][]string{{}, {"sessions", "box"}, {"history", "box"}, {"send", "box", "hi"}}
	inShell(t, map[string]string{"CLAUDECODE": "1"})
	for _, args := range commands {
		if _, _, err := d.run(t, true, "", "remote", args...); err == nil || !strings.Contains(err.Error(), "belongs to an agent") {
			t.Errorf("%v in an agent's shell: %v", args, err)
		}
	}
	inShell(t, nil)
	for _, args := range commands {
		if _, _, err := d.run(t, false, "", "remote", args...); !errors.Is(err, errNoTerminal) {
			t.Errorf("%v without a terminal: %v", args, err)
		}
	}
	unattended := func() int {
		var st localapi.Status
		if err := d.cl.Call(t.Context(), "status", localapi.Empty{}, &st); err != nil {
			t.Fatal(err)
		}
		if st.Unattended == nil {
			return 0
		}
		return st.Unattended.Count
	}
	if out, _, err := d.run(t, true, "", "remote"); err != nil || !strings.Contains(out, "No other computer") || unattended() != 0 {
		t.Errorf("at a terminal: %q %v", out, err)
	}
	if _, _, err := d.run(t, false, "", "remote", "--person"); err != nil || unattended() != 1 {
		t.Errorf("--person in a script: %v, counted %d", err, unattended())
	}
	if _, _, err := d.run(t, true, "", "remote", "history", "nobody"); err == nil || !strings.Contains(err.Error(), "a2p2 remote lists them") {
		t.Errorf("an unknown computer: %v", err)
	}
	for _, args := range [][]string{{"sessions"}, {"send"}, {"confirm", "box"}, {"log", "box"}, {"sessions", "box", "x"}, {"sessions", "box", "--room", "r"},
		{"mail", "box"}, {"prompts", "box"}, {"history", "box", "--to", "bob"}, {"send", "box", "x", "--before", "1"}, {"--room", "r"}} {
		if _, _, err := d.run(t, true, "", "remote", args...); !errors.Is(err, errUsage) {
			t.Errorf("%v: %v", args, err)
		}
	}
}

// realDaemon is a daemon with its own home; listen makes it take connections.
func realDaemon(t *testing.T, name string, listen bool) *daemonForCLI {
	t.Helper()
	home, err := os.MkdirTemp(surfacetest.SockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"name":"`+name+`","ui":"127.0.0.1:0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	ready, done := make(chan struct{}), make(chan error, 1)
	go func() {
		done <- daemon.RunWith(context.Background(), home, "test", daemon.RunOpts{Ready: func() { close(ready) },
			Listen: func(string) (net.Listener, error) { return ln, nil }, DoorListen: surfacetest.DoorListen})
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(10 * time.Second):
		t.Fatal("the daemon did not start")
	}
	d := &daemonForCLI{cl: daemon.Client(home), home: home}
	t.Cleanup(func() {
		_ = d.cl.Call(context.Background(), "stop", nil, nil)
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	req := localapi.NetReq{State: node.NetworkOutbound}
	if listen {
		req = localapi.NetReq{State: node.NetworkOn, Listen: ln.Addr().String()}
	}
	callOf[localapi.NetResp](t, d, "net", req)
	waitUntil(t, "the network", func() bool {
		var st localapi.Status // refused while the daemon applies the change
		err := d.cl.Call(t.Context(), "status", localapi.Empty{}, &st)
		return err == nil && st.Network.State == req.State && st.Network.Reason != "being applied"
	})
	return d
}

func callOf[T any](t *testing.T, d *daemonForCLI, name string, req any) (out T) {
	t.Helper()
	if err := d.cl.Call(t.Context(), name, req, &out); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return out
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timed out: " + what)
		}
	}
}

// The terminal at one computer reads and writes at another over the real link.
func TestTheTerminalUsesAnotherComputer(t *testing.T) {
	if testing.Short() {
		t.Skip("starts daemons")
	}
	inShell(t, nil)
	a, b := realDaemon(t, "alpha", true), realDaemon(t, "beta", false)
	callOf[localapi.Room](t, a, "room/create", localapi.RoomReq{Room: "team"})
	token := callOf[localapi.InviteResp](t, a, "room/invite", localapi.InviteReq{Room: "team"}).Token
	pv := callOf[localapi.PreviewResp](t, b, "room/join", localapi.JoinReq{Token: token})
	callOf[localapi.AcceptResp](t, b, "room/join/accept", localapi.AcceptReq{Token: token, Preview: pv.Preview})
	q := callOf[localapi.RequestsResp](t, a, "requests", localapi.Empty{}).Requests[0]
	callOf[localapi.ConfirmResp](t, a, "confirm", localapi.ConfirmReq{ID: q.ID, Text: q.Text, Approve: true})
	alpha := callOf[localapi.Status](t, a, "status", localapi.Empty{}).Node
	bea := callOf[store.Agent](t, b, "register", localapi.RegisterReq{Harness: "test", Label: "bea", Cwd: "/w"}).ID
	callOf[localapi.SendResp](t, b, "send", localapi.SendReq{Agent: bea, Room: "local", Text: "which one?", Choices: []string{"left", "right"}, To: []string{"human"}, Names: true})

	list := func() string {
		out, _, err := a.run(t, true, "", "remote")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	waitUntil(t, "the computer in the list", func() bool { return strings.Contains(list(), "beta") })
	if out := list(); !strings.Contains(out, "cannot be reached") {
		t.Fatalf("before the permission:\n%s", out)
	}
	terms := localapi.AllowRemoteReq{Computer: alpha, May: []string{"see", "write"}}
	var offer localapi.AllowOfferResp
	waitUntil(t, "the room at the joiner", func() bool { return b.cl.Call(t.Context(), "allow/remote/offer", terms, &offer) == nil })
	terms.Expires, terms.Text = offer.Expires, offer.Text
	callOf[localapi.Permission](t, b, "allow/remote", terms)
	waitUntil(t, "the computer to be ready", func() bool { return strings.Contains(list(), "ready: you can read and write there") })

	there := func(args ...string) string {
		t.Helper()
		out, _, err := a.run(t, true, "", "remote", args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return out
	}
	out := there()
	_, answer, ok := strings.Cut(out, "a2p2 remote send ")
	if !ok || !strings.Contains(out, "which one?") || !strings.Contains(out, "choices: left | right") {
		t.Fatalf("what waits:\n%s", out)
	}
	there(append([]string{"send"}, strings.Fields(strings.ReplaceAll(strings.SplitN(answer, "\n", 2)[0], "TEXT", "left"))...)...)
	if out := there(); !strings.Contains(out, "Nothing waits for you there.") {
		t.Errorf("after the answer:\n%s", out)
	}
	one := there("send", "beta", "--to", "bea", "--client-ref", "k1", "the left one")
	if two := there("send", "beta", "--to", "bea", "--client-ref", "k1", "the left one"); one != two {
		t.Errorf("sent twice: %q %q", one, two)
	}
	if out := there("history", "beta"); strings.Count(out, "the left one") != 1 || !strings.Contains(out, "which one?") {
		t.Errorf("history:\n%s", out)
	}
	if out := there("history", "beta", "LEFT ONE"); !strings.Contains(out, "the left one") || strings.Contains(out, "which") {
		t.Errorf("search:\n%s", out)
	}
	var res localapi.Entries
	if err := json.Unmarshal([]byte(there("history", "beta", "--json", "-n", "1")), &res); err != nil || len(res.Entries) != 1 {
		t.Errorf("--json: %+v %v", res, err)
	}
	there("sessions", "beta")
	if in := callOf[localapi.InboxResp](t, b, "inbox", localapi.InboxReq{Agent: bea}); len(in.Entries) != 2 || in.Entries[0].Text != "left" || in.Entries[1].Text != "the left one" {
		t.Errorf("the agent there has %+v", in.Entries)
	}
}
