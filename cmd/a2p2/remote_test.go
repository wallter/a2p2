package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/surfacetest"
)

// sharedWith is a machine for the CLI that shares a room with another.
func sharedWith(t *testing.T) (d *daemonForCLI, other string) {
	t.Helper()
	p := surfacetest.NewPair(t)
	return &daemonForCLI{s: p.Far.S, cl: p.Far.C}, p.Here.ID
}

func TestAllowRemoteIsForThePersonAtATerminal(t *testing.T) {
	d, other := sharedWith(t)
	args := []string{"remote", "--computer", other}
	inShell(t, nil)
	if _, _, err := d.run(t, false, "yes\n", "allow", args...); !errors.Is(err, errNoTerminal) {
		t.Errorf("away from a terminal: %v", err)
	}
	if _, _, err := d.run(t, true, "yes\n", "allow", append(args, "--person")...); !errors.Is(err, errUsage) {
		t.Errorf("--person: %v", err)
	}
	if _, _, err := d.run(t, true, "no\n", "allow", args...); err == nil {
		t.Error("allowed after no")
	}
	for _, bad := range [][]string{{"remote"}, append(args, "--join"), append(args, "--room", "team"), {"setup", "--room", "team", "--computer", other}} {
		if _, _, err := d.run(t, true, "yes\n", "allow", bad...); !errors.Is(err, errUsage) {
			t.Errorf("%v: %v", bad, err)
		}
	}
	inShell(t, map[string]string{"CLAUDECODE": "1"})
	if _, _, err := d.run(t, true, "yes\n", "allow", args...); err == nil || !strings.Contains(err.Error(), "belongs to an agent") {
		t.Errorf("in an agent's shell: %v", err)
	}
	if gs, err := d.s.Grants(context.Background()); err != nil || len(gs) != 0 {
		t.Fatalf("given all the same: %+v %v", gs, err)
	}
}

func TestAllowRemoteFromTheYesToTheLogAndTheStop(t *testing.T) {
	inShell(t, nil)
	d, other := sharedWith(t)
	ctx := context.Background()
	_, shown, err := d.run(t, true, "yes\n", "allow", "remote", "--computer", other)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{other, "can read all your sessions and messages here and write as you until ", "can direct your agents", "Type yes"} {
		if !strings.Contains(shown, w) {
			t.Errorf("shown before the yes, without %q:\n%s", w, shown)
		}
	}
	serve := remote.NewServe(localapi.RemoteHost(d.s, "t"))
	send := func() remote.Reply {
		return serve(ctx, other, remote.Request{Op: "send", Key: "k", Args: []byte(`{"text":"words of the person"}`)})
	}
	if r := send(); r.Code != "" {
		t.Fatalf("%+v", r)
	}
	if out, _, err := d.run(t, false, "", "remote", "log"); err != nil || !strings.Contains(out, "send  room") || !strings.Contains(out, "ok") || strings.Contains(out, "words") {
		t.Errorf("log: %q %v", out, err)
	}
	for _, c := range [][]string{{"allow", "list"}, {"status"}} {
		if out, _, err := d.run(t, false, "", c[0], c[1:]...); err != nil || !strings.Contains(out, "write as you until") || !strings.Contains(out, other) {
			t.Errorf("a2p2 %v: %q %v", c, out, err)
		}
	}
	if out, _, err := d.run(t, true, "", "allow", "stop"); err != nil || !strings.Contains(out, "can do nothing here any more") || strings.Contains(out, "a2p2 net off") {
		t.Errorf("stop: %q %v", out, err)
	}
	if r := send(); r.Code != remote.CodeNotAllowed {
		t.Errorf("after the stop: %+v", r)
	}
	if out, _, err := d.run(t, true, "", "allow", "dismiss"); err != nil || !strings.Contains(out, "a person stopped it") {
		t.Errorf("dismiss: %q %v", out, err)
	}
	if _, _, err := d.run(t, false, "", "remote"); !errors.Is(err, errUsage) {
		t.Errorf("a2p2 remote alone: %v", err)
	}
}
